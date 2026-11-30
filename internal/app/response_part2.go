// 本文件由 response.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"bufio"
	"context"
	"encoding/json"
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
func pipeStream(w http.ResponseWriter, flusher http.Flusher, body io.ReadCloser, isResponses, isAnthropic bool, proto, modelHint string, repCfg *RepetitionConfig) StreamOutcome {
	var out StreamOutcome

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	if o, done := pipeSpecialProto(w, flusher, body, proto, modelHint, isResponses, isAnthropic, out); done {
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
	var repDet *RepetitionDetector
	if repCfg != nil {
		repDet = NewRepetitionDetector(*repCfg)
	}

	write := func(s string) {
		if s == "" {
			return
		}
		_, _ = io.WriteString(w, s)
		flusher.Flush()
		out.WroteAny = true
	}

	for sc.Scan() {
		line := sc.Text()
		// [DONE] 是上游的「正文结束」信号：转发完就收尾，不再等上游 EOF。
		// 客户端读到它会立刻关闭连接，而我们继续读上游时 r.Context() 已被取消，
		// 读操作返回 context.Canceled，整条成功请求就被记成 502。
		isDoneFrame := line == "data: [DONE]"
		if traeConv != nil {
			// Trae 转换器逐行工作，输出已是 chat 帧
			conv := traeConv.Feed(line)
			// 指标必须在这里采，不能 `continue` 跳过。
			//
			// 2026-11-27 修复：此前这里直接 continue，绕过了下方的
			// collectFrameMetrics / scanChatFrames，于是 Trae 源的
			// finish_reason 恒为 NULL、tool_calls_count 恒为 0、usage 靠
			// 收尾的 traeConv.Usage() 兜。表现就是「Trae 源的工具调用
			// 在日志里完全看不见」，排查时误判成「模型不肯调工具」。
			// 转换器吐出的已经是标准 chat 帧，与下方 chat 路径同构，
			// 因此复用同一套扫描逻辑即可。
			if conv != "" {
				for _, convLine := range strings.Split(conv, "\n") {
					convLine = strings.TrimSpace(convLine)
					if !strings.HasPrefix(convLine, "data:") {
						continue
					}
					convPayload := strings.TrimSpace(strings.TrimPrefix(convLine, "data:"))
					if convPayload == "" || convPayload == "[DONE]" {
						continue
					}
					var frame map[string]any
					if json.Unmarshal([]byte(convPayload), &frame) == nil {
						collectFrameMetrics(frame, &out)
					}
					scan := scanChatFrames(convLine, &meta)
					if scan.FrSeen {
						frSeen = true
					}
				}
			}
			if toClient != nil {
				// 出向转换器按 "\n\n" 切帧：逐行喂并补回换行，
				// 空行自然拼成帧边界，与上游原始文本等价。
				write(toClient.Feed(conv))
			} else {
				write(conv)
			}
			continue
		}

		// 累计指标（两种客户端都要：写日志与扣费依赖它）
		if strings.HasPrefix(line, "data:") {
			payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if payload != "" && payload != "[DONE]" {
				var frame map[string]any
				if json.Unmarshal([]byte(payload), &frame) == nil {
					collectFrameMetrics(frame, &out)
				}
			}
			scan := scanChatFrames(line, &meta)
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
			// 复读检测只看正文增量（reasoning 不算，思考内容本就可能高度重复）
			if repDet != nil {
				if delta := StreamTextDelta(line); delta != "" && repDet.Feed(delta) {
					// 判定复读：先给客户端一个正常收尾，再停止转发。
					// 直接断流会让客户端卡住或报错，收尾事件必须发。
					write(toClient.Finish())
					out.FinishRsn = "repetition"
					return out
				}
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
		// chat 客户端：复读检测命中后先补末帧再停止，保证客户端能正常结束
		if repDet != nil {
			if delta := StreamTextDelta(line); delta != "" && repDet.Feed(delta) {
				write(ChatFinalChunk(&meta, &out.Usage))
				write("data: [DONE]\n\n")
				out.FinishRsn = "repetition"
				return out
			}
		}
		writeSSELine(w, flusher, line)
		out.WroteAny = true
		if isDoneFrame {
			break
		}
	}
	// 2026-11-30：客户端在流末尾关闭连接会让上游读取返回 context.Canceled，
	// 这不是上游失败——内容已经全部写给客户端了（nginx 侧是 200 + 完整正文）。
	// 把这种取消判成失败，会写一条 502，并让密钥 consecutive_fail 累计到降级，
	// 表现为「日志全是 502、账号莫名其妙换人」。这里只放行真正的读错。
	if err := sc.Err(); err != nil && !errors.Is(err, context.Canceled) {
		out.Err = err
	}
	if traeConv != nil {
		if toClient != nil {
			write(toClient.Feed(traeConv.Finish()))
		} else {
			write(traeConv.Finish())
		}
		if u := traeConv.Usage(); u != nil {
			out.Usage = *u
		}
		out.ErrMsg = traeConv.SSEError()
	}

	// 收尾：转换器补发各自协议的结束事件
	if toClient != nil {
		write(toClient.Finish())
		if anthConv != nil {
			if u := anthConv.Usage(); u != nil {
				out.Usage = *u
			}
			if r := anthConv.FinishReason(); r != "" {
				out.FinishRsn = r
			}
		}
	} else if !frSeen {
		// 上游直接断流（没有 [DONE]）时也给 chat 客户端补末帧
		write(ChatFinalChunk(&meta, &out.Usage))
	}
	return out
}
