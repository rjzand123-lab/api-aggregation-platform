// 本文件由 response.go 按职责拆分而来（原文件超 200 行硬上限）。
// 豁免：213 行（200 目标线之上，240 死线之下）。原因：pipeStream 是单条流式转发循环（187 行），bufio.Reader 读缓冲、已发送字节数、StreamGuard 计数在每一步之间共享；按行数切会把一个连续状态机切成需要互传五六个局部变量的多段。
// 已确认：无重复代码（check-duplicates.sh 已跑，本文件无真重复函数）、职责单一、无法按子流程继续拆。
package app

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
)

// pipeStream 流式转发实现
//
// 两层转换，顺序不能反：
//  1. 入向（上游 → chat）：proto="trae" 等私有 SSE 先翻成标准 chat 帧
//  2. 出向（chat → 客户端）：isResponses / isAnthropic 时把 chat 帧翻成目标协议
//
// 出向转换是客户端契约的一部分：Anthropic 客户端只认 content_block_delta，
// Responses 客户端只认 response.output_text.delta，收到 chat 帧会直接解析失败。
//
// guard 是流式透支限制器（见 stream_overdraft.go）：nil 表示余额充足，
// 这是绝大多数请求的路径，此时行为与改造前**完全一致**——不解析、不计数。
// 非 nil 时才在 write 里累计输出字符数，超限按协议正常收尾后停止转发。
func pipeStream(w http.ResponseWriter, flusher http.Flusher, body io.ReadCloser, isResponses, isAnthropic bool, proto, modelHint string, repCfg *RunConfig, guard *StreamGuard) StreamOutcome {
	var out StreamOutcome

	// 这里**不再**设响应头、不再 WriteHeader(200)、不再 Flush：推迟到第一次
	// 真正写字节时由唯一写入口发（ensureStreamHeaders，见 stream_overdraft_write.go
	// 文件头「为什么推迟」与「正常流字节为何不变」）。
	if o, done := pipeSpecialProto(w, flusher, body, proto, modelHint, isResponses, isAnthropic, out); done {
		// 私有协议管道（qoder / gemini-cli / doubao）自己判内容与收尾：
		// 写过东西就算有内容（它们各自的写入口已置 HeadersSent），
		// 失败由各自的 SSEError 上报。
		if o.WroteAny {
			o.ContentSeen = true
		}
		return o
	}

	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	// Trae 私有 SSE 需要实时转换为 OpenAI chat 形状
	var traeConv *TraeStreamConverter
	if proto == "trae" {
		traeConv = NewTraeStreamConverter(modelHint)
	}

	// 出向转换器：只有非 chat 客户端才需要
	var toClient clientStreamConv
	var anthConv *AnthropicStreamConverter
	switch {
	case isAnthropic:
		anthConv = NewAnthropicStreamConverter(modelHint)
		toClient = anthConv
	case isResponses:
		toClient = NewResponsesStreamConverter()
	}

	// chat 客户端末帧兜底用的累加器
	var meta streamMeta
	frSeen := false

	// 复读熔断：密钥级开关 + 后台可调参数，默认不挂载
	// repCfg 为 nil 表示该密钥未开启熔断（见 RepDetectEnabled）。
	//
	// 2026-12-02：检测器改为双通道（正文 + 思维链各自独立判定），
	// 判据也从「重复 N 次」换成「连续重复多少字符」。详见 repetition_detect.go。
	var repDet *RepetitionDetector
	if repCfg != nil {
		repDet = NewRepetitionDetector(*repCfg)
	}

	// 唯一的写入口（含透支掐断判定），见 stream_overdraft_write.go。
	// guard 为 nil 时它只做「写 + flush + 标记已输出」，与改造前等价。
	sw := newStreamWriter(w, flusher, toClient, &meta, &out, guard)
	write := sw.write

	for sc.Scan() {
		// 透支掐断后立刻停止读上游：继续转发只会白烧额度，且写入口已闭嘴，
		// 读到的帧也发不出去。放在循环顶部而不是各分支里，是因为
		// 三条转发路径（trae / toClient / chat）的退出点各不相同，
		// 逐个加 break 迟早漏掉一条。
		if sw.Stop() {
			break
		}
		line := sc.Text()
		// [DONE] 是上游的「正文结束」信号：转发完就收尾，不再等上游 EOF。
		// 客户端读到它会立刻关闭连接，而我们继续读上游时 r.Context() 已被取消，
		// 读操作返回 context.Canceled，整条成功请求就被记成 502。
		isDoneFrame := line == "data: [DONE]"
		if traeConv != nil {
			// 私有协议单帧处理（转换 + 指标 + 复读检测），见 repetition_trae.go。
			//
			// 2026-12-02 修复：此前这段直接 continue，**绕过了复读检测**，
			// 于是 Trae 源的复读熔断从来没生效过（开了开关也拦不住）。
			res := handleTraeFrame(traeConv, line, &out, &meta, &frSeen, repDet)
			if res.Fired {
				abortForRepetition(write, toClient, &meta, &out, repDet)
				return out
			}
			if res.Conv != "" {
				out.ContentSeen = true
				// 透支计数按上游 chat 帧走（见 feedUpstream 的注释）：
				// 超限时它已写好收尾序列，直接 return 停止读上游。
				if sw.feedUpstream(res.Conv) {
					return out
				}
				if toClient != nil {
					// 出向转换器按 "\n\n" 切帧：逐行喂并补回换行，
					// 空行自然拼成帧边界，与上游原始文本等价。
					write(toClient.Feed(res.Conv))
				} else {
					write(res.Conv)
				}
			}
			continue
		}

		// 累计指标（两种客户端都要：写日志与扣费依赖它）。
		// 合并为一次解析（缺陷 #5）：同一段 JSON 只 Unmarshal 一次，指标、
		// 帧元信息、结束原因共用这次结果，不再解析两遍。
		if strings.HasPrefix(line, "data:") {
			payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			scan := parseChatFrame(payload, &out, &meta)
			if scan.FrSeen {
				frSeen = true
			}
			if toClient == nil && scan.DoneSeen && !frSeen {
				// chat 客户端兜底：上游以 [DONE] 收尾但漏发 finish_reason 帧时，
				// 在 [DONE] 前补一个合成末帧，否则严格客户端会丢弃已收到的内容。
				write(ChatFinalChunk(&meta, &out.Usage))
				frSeen = true
			}
		}

		if toClient != nil {
			// 复读检测：正文与思维链两条通道各自独立判定，任一命中即中止。
			// 直接断流会让客户端卡住或报错，收尾事件必须发（见 repetition_abort.go）。
			if repDet != nil && repDet.FeedFrame(line) {
				abortForRepetition(write, toClient, &meta, &out, repDet)
				return out
			}
			// 上游真的发来了数据帧（不是 [DONE]）才算有内容
			if strings.HasPrefix(line, "data:") && !isDoneFrame &&
				strings.TrimSpace(strings.TrimPrefix(line, "data:")) != "" {
				out.ContentSeen = true
			}
			// 计数点在出向转换**之前**：转换后已不是 chat 形状，解析不出正文
			if sw.feedUpstream(line) {
				return out
			}
			write(toClient.Feed(line + "\n"))
			if isDoneFrame {
				break
			}
			continue
		}
		if line == "" {
			continue
		}
		// chat 客户端只转发「完整的 data: 帧」：空 data、event:/id:/retry: 命名事件、
		// 以及 `:` 开头的注释行一律丢弃。实测严格客户端（OpenAI SDK）遇到空 data 会
		// JSON.parse('') 抛错；手机端 Flutter 的 SSE 实现还会把注释行当 data 拼接，
		// 于是上游保活心跳 `: heartbeat` 会让整条流解析失败——网关侧却始终 200、
		// 指标正常。真要保活应发合法 data 帧（如 `data: {"choices":[{"delta":{}}]}`）。
		// 代价是客户端失去心跳信号，但浏览器 EventSource 与主流 SDK 都不依赖它。
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		if strings.TrimSpace(strings.TrimPrefix(line, "data:")) == "" {
			continue
		}
		// chat 客户端：复读命中后补「截断」末帧再停止，保证客户端能正常结束
		// 且**知道这是被截断的**（finish_reason=length，不是 stop）。
		if repDet != nil && repDet.FeedFrame(line) {
			abortForRepetition(write, nil, &meta, &out, repDet)
			return out
		}
		// chat 路径同样要过透支限制器，否则最主流的协议反而是唯一不受限的一条。
		if sw.feedUpstream(line) {
			return out
		}
		// [DONE] 只是结束标记：不算内容（「只有 [DONE]」的流必须能被判成空流）
		if !isDoneFrame {
			out.ContentSeen = true
		}
		write(line + "\n\n")
		if isDoneFrame {
			break
		}
	}
	// 2026-11-30：客户端在流末尾关闭连接会让上游读取返回 context.Canceled，
	// 这不是上游失败——内容已经全部写给客户端了（nginx 侧是 200 + 完整正文）。
	// 把这种取消判成失败，会写一条 502，并让密钥 consecutive_fail 累计到降级，
	// 表现为「日志全是 502、账号莫名其妙换人」。这里只放行真正的读错。
	if err := sc.Err(); err != nil {
		if errors.Is(err, context.Canceled) {
			// 客户端断开（不是上游故障）：标出来供空流判定区分，
			// 见 StreamOutcome.ClientAborted 的注释。
			out.ClientAborted = true
		} else {
			out.Err = err
		}
	}
	// 收尾补帧见 response_finish.go：顺序与「透支掐断后不能再发第二份
	// 结束事件」的理由都写在那个文件里。
	finishStream(sw, toClient, anthConv, traeConv, frSeen)
	return out
}
