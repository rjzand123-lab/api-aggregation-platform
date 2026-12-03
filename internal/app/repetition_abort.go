// 流式管道里的复读熔断接入点。
//
// 从 response_part2.go 拆出（2026-12-02）：原文件 226 行，接入双通道检测
// 后必然超 240 死线。这里只放「检测命中后怎么收尾」这一件事，
// 管道主流程仍在 response_part2.go。
//
// ## 为什么两种客户端要分别收尾
//
// 出向协议不同，收尾方式就不同：
//   - chat 客户端：补一个 finish_reason 末帧 + [DONE]
//   - responses / anthropic 客户端：交给各自的转换器 Finish()
//
// 唯一的要求是一致的：**必须让客户端知道这是被截断的，不是正常结束**。
// 此前 chat 路径一律写死 finish_reason="stop"，用户拿到半截回答却毫无提示。
package app

import "time"

// repetitionFinishReason 复读熔断中止时写进日志的 finish_reason
//
// 与发给客户端的 finish_reason（"length"）刻意不同：
//   - 日志要精确区分「复读中止」与其他截断，便于统计误伤率
//   - 客户端只能用协议枚举内的值，否则严格客户端会解析失败
//
// 两者分离，各自满足各自的要求，不要把日志值改成 length——那样就再也
// 分不清「模型真到长度上限」和「被网关砍掉」了。
const repetitionFinishReason = "repetition"

// RepetitionClientNote 给客户端看的中文说明
//
// 要求（用户 2026-12-02）：「结束本轮回答和思考，并且返回给客户端为什么」。
// 文案必须说清三件事：发生了什么、为什么被中止、怎么办——否则用户只看到
// 半截输出，会以为是自己网络断了或者模型坏了。
//
// 注意：不出现源名、密钥、上游真名，与其它对外文案同一脱敏口径。
func RepetitionClientNote(channel string) string {
	area := "回答内容"
	if channel == "reasoning" {
		area = "思考过程"
	}
	return "\n\n[网关提示] 模型输出陷入循环：" + area + "开始反复重复同样的内容，" +
		"已被网关中止以避免继续消耗额度。这是上游模型本次生成异常，" +
		"不是你的请求有问题——请直接重试；若反复出现，请换个模型或缩短上下文后再试。"
}

// abortForRepetition 复读命中后的统一收尾
//
// 三处调用点（私有协议 / responses-anthropic 客户端 / chat 客户端）的收尾
// 动作完全相同：写收尾帧 + 记录日志原因 + 记录命中通道。抽出来避免三份
// 复制粘贴——将来要改「中止时还能做什么」，只改这一处。
func abortForRepetition(w func(string), toClient clientStreamConv, meta *streamMeta,
	out *StreamOutcome, repDet *RepetitionDetector) {
	hit := repDet.HitChannel()
	w(repetitionAbort(toClient, meta, &out.Usage, hit))
	out.FinishRsn = repetitionFinishReason
	out.RepetitionHit = hit
}

// repetitionAbort 复读命中后的收尾
//
// 只是把复读专用文案交给 abortWithNote——收尾序列与透支掐断共用一份，
// 两处各写一份的话，将来改协议收尾只改一处就会分叉。
func repetitionAbort(toClient clientStreamConv, meta *streamMeta, usage *Usage, channel string) string {
	return abortWithNote(toClient, meta, usage, RepetitionClientNote(channel))
}

// abortWithNote 任意「中途掐断」场景的统一收尾
//
// 返回要写给客户端的文本。调用方写完即应 return。
// 目前两个使用者：复读熔断（repetitionAbort）与流式透支掐断（overdraftAbort）。
//
// 收尾分两步，顺序不能反：
//  1. **说明帧**：把说明文案作为正文增量发出去
//     （用户明确要求「返回给客户端为什么」，只给 finish_reason 不够——
//     绝大多数客户端只把 length 显示成「已截断」，不会说明原因）
//  2. **结束帧**：finish_reason=length + [DONE]（chat）或转换器 Finish()
//
// 为什么说明走正文增量而不是另造事件：chat / responses / anthropic 三套
// 协议的流式事件都是封闭集合，塞自定义事件会让严格客户端解析失败。
// 走正文增量是唯一三方都必然渲染的通道。
//
// 为什么用 "length" 而不是自定义结束原因：三套协议的 stop_reason 都是
// 封闭枚举，自定义值同样会被丢弃。 "length" 是三方都认的「因长度/预算
// 被截断」，语义上最接近，客户端会显示截断提示并允许重试。
func abortWithNote(toClient clientStreamConv, meta *streamMeta, usage *Usage, note string) string {
	if toClient != nil {
		// 出向转换器：先把说明当成一个普通 chat 增量喂进去，
		// 它会按目标协议转成对应的文本事件，再补发收尾序列。
		var out string
		out += toClient.Feed(noteFrame(meta, note))
		out += toClient.Finish()
		return out
	}
	// chat 客户端：说明帧 + 截断末帧 + [DONE]
	return noteFrame(meta, note) +
		ChatFinalChunkWithReason(meta, usage, "length") +
		"data: [DONE]\n\n"
}

// noteFrame 把一段说明文字包成标准 chat SSE 增量帧
//
// id/created/model 沿用上游真实帧（meta），避免客户端把说明当成另一条消息。
func noteFrame(meta *streamMeta, text string) string {
	id := ""
	created := time.Now().Unix()
	model := ""
	if meta != nil {
		if meta.ID != "" {
			id = meta.ID
		}
		if meta.Created > 0 {
			created = meta.Created
		}
		model = meta.Model
	}
	if id == "" {
		id = "chatcmpl-" + randomHex(12)
	}
	obj := map[string]any{
		"id":      id,
		"object":  "chat.completion.chunk",
		"created": created,
		"model":   model,
		"choices": []any{
			map[string]any{
				"index":         0,
				"delta":         map[string]any{"content": text},
				"finish_reason": nil,
			},
		},
	}
	return "data: " + mustJSONLine(obj) + "\n\n"
}
