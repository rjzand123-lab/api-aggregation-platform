// 流式帧工具：chat SSE 的扫描、末帧合成
//
// 对应 PHP common/stream-frames.php 中 chat 客户端相关的部分。
//
// 为什么需要「末帧兜底」：部分上游以 `data: [DONE]` 收尾但从不发带
// finish_reason 的帧。严格客户端（Vercel AI SDK v2 等）会因此报
// "Stream ended without finish_reason" 并丢弃已收到的内容。网关在 [DONE]
// 之前补一个合成的末帧，客户端就能正常结束。
//
// 只在 chat 客户端路径上生效：responses / anthropic 客户端由各自的转换器
// 负责收尾事件，不需要这层兜底（重复补帧会让客户端多收到一个空 choice）。
package app

import (
	"encoding/json"
	"strings"
	"time"
)

// streamMeta 最近一帧的元信息，供合成末帧复用
//
// 合成末帧必须带上与真实帧相同的 id/created/model，否则某些客户端会把
// 末帧当成另一条消息。
type streamMeta struct {
	ID      string
	Created int64
	Model   string
	Seen    bool
}

// streamScanResult 一次扫描的结论
type streamScanResult struct {
	FrSeen    bool // 是否出现过非空 finish_reason
	DoneSeen  bool // 是否出现独立的 [DONE] 帧
	FinishRsn string
	ToolCalls int
}

// scanChatFrames 扫描一段 chat SSE 文本，累计帧元信息与结束原因
//
// 输入可以是多帧拼在一起的文本（一次 chunk 里可能有多帧）。
// meta 为累加器：跨 chunk 保留最近一次的 id/created/model。
func scanChatFrames(chunk string, meta *streamMeta) streamScanResult {
	var res streamScanResult
	for _, line := range strings.Split(chunk, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(line[5:])
		if data == "" {
			continue
		}
		if data == "[DONE]" {
			res.DoneSeen = true
			continue
		}
		var j map[string]any
		if json.Unmarshal([]byte(data), &j) != nil {
			continue
		}
		if id := strOf(j, "id"); id != "" {
			meta.ID = id
			meta.Seen = true
		}
		if v, ok := j["created"]; ok && v != nil {
			meta.Created = int64(firstInt(j, "created"))
			meta.Seen = true
		}
		if m := strOf(j, "model"); m != "" {
			meta.Model = m
			meta.Seen = true
		}
		ch := firstChoice(j)
		if ch == nil {
			continue
		}
		if fr, ok := ch["finish_reason"].(string); ok && fr != "" {
			res.FrSeen = true
			res.FinishRsn = fr
		}
		// 工具调用按 index 计数：同一 index 会分多帧增量，取最大 index+1
		if delta, ok := ch["delta"].(map[string]any); ok {
			if tcs, ok := delta["tool_calls"].([]any); ok {
				maxIdx := -1
				for k, item := range tcs {
					idx := k
					if tc, ok := item.(map[string]any); ok {
						if _, has := tc["index"]; has {
							idx = firstInt(tc, "index")
						}
					}
					if idx > maxIdx {
						maxIdx = idx
					}
				}
				if maxIdx+1 > res.ToolCalls {
					res.ToolCalls = maxIdx + 1
				}
			}
		}
	}
	return res
}

// ChatFinalChunk 合成 chat 流式末帧（finish_reason=stop + 可选 usage）
//
// 返回完整的一帧 SSE 文本（含结尾的两个换行）。
func ChatFinalChunk(meta *streamMeta, usage *Usage) string {
	return ChatFinalChunkWithReason(meta, usage, "stop")
}

// ChatFinalChunkWithReason 合成指定 finish_reason 的 chat 流式末帧
//
// 为什么需要它（2026-12-02）：复读熔断中止生成时，此前一律用 ChatFinalChunk
// 写死 finish_reason="stop"，客户端因此**完全不知道输出是被截断的**——它以为
// 模型正常说完了。用户拿到半截回答却没有任何提示，日志里虽有
// finish_reason=repetition，但那是事后翻日志才看得到的。
//
// 现在截断路径显式传 "length"（OpenAI 标准语义：因长度被截断），
// 所有 SDK 都认这个值，客户端会显示「回答被截断」，也能据此重试。
//
// reason 为空时回落 "stop"，保证调用方传空串不会产出非法帧。
func ChatFinalChunkWithReason(meta *streamMeta, usage *Usage, reason string) string {
	if reason == "" {
		reason = "stop"
	}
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
				"delta":         map[string]any{},
				"finish_reason": reason,
			},
		},
	}
	if usage != nil {
		u := map[string]any{
			"prompt_tokens":     usage.Prompt,
			"completion_tokens": usage.Completion,
			"total_tokens":      usage.Total,
		}
		if usage.Cached > 0 {
			u["prompt_tokens_details"] = map[string]any{"cached_tokens": usage.Cached}
		}
		obj["usage"] = u
	}
	return "data: " + mustJSONLine(obj) + "\n\n"
}
