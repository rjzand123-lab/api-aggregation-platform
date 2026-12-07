// 流式帧单次解析（2026-12-07 审查 #5）。
//
// 早期 chat 客户端路径对每个 data: 帧做两次 json.Unmarshal：
// 一次给 collectFrameMetrics 累计用量，一次在 scanChatFrames 里再解析出
// 帧元信息与结束原因。响应体是整条链路里数据量最大的部分，等于把上游输出
// 解码两遍。这里合并成一次解析、两处共用同一份 map，且保持副作用顺序
// （先累计指标，再更新帧元信息与结束原因）。
package app

import "encoding/json"

// parseChatFrame 解析一段（已去除 "data:" 前缀并 TrimSpace 的）SSE 载荷，
// 一次完成：指标累计（collectFrameMetrics）+ 帧元信息更新 + 结束原因判定。
//
// payload 为 "[DONE]" 时只置 DoneSeen，不做 JSON 解析（与旧逻辑一致）。
func parseChatFrame(payload string, out *StreamOutcome, meta *streamMeta) streamScanResult {
	var res streamScanResult
	if payload == "" {
		return res
	}
	if payload == "[DONE]" {
		res.DoneSeen = true
		return res
	}
	var j map[string]any
	if json.Unmarshal([]byte(payload), &j) != nil {
		return res
	}
	// 1) 指标（chat 与 anthropic 形状都在 collectFrameMetrics 内处理）
	collectFrameMetrics(j, out)
	// 2) 帧元信息（合成末帧复用 id/created/model）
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
	// 3) 结束原因判定（调用方只用 FrSeen / DoneSeen）
	if ch := firstChoice(j); ch != nil {
		if fr, ok := ch["finish_reason"].(string); ok && fr != "" {
			res.FrSeen = true
			res.FinishRsn = fr
		}
	}
	return res
}
