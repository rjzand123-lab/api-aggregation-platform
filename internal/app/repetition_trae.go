// 私有协议（Trae 等）流式转发的单帧处理。
//
// 从 response_part2.go 拆出（2026-12-02）：原文件接入双通道复读检测后达
// 228 行，逼近 240 死线；Trae 分支本身是独立职责（入向协议转换 + 指标采集），
// 拆出来后主循环只剩「chat 帧怎么转发」一条主线。
//
// ## 2026-12-02 顺带修掉的缺陷
//
// 拆之前这段在 `if traeConv != nil {` 里以 `continue` 结束，直接跳过了
// 下方的复读检测——**Trae 源的复读熔断从来没生效过**。用户开了开关、以为
// 有保护，实际思维链和正文死循环都拦不住。
//
// 现在本函数自己做检测，命中时返回 fired=true，调用方据此收尾并返回。
package app

import (
	"encoding/json"
	"strings"
)

// traeFrameResult 单帧处理结果
type traeFrameResult struct {
	// Conv 已转换为 chat 形状、应写给客户端的内容
	Conv string
	// Fired 复读熔断命中（调用方应立即收尾返回）
	Fired bool
	// HitChannel 命中通道（Fired 为 true 时有意义）
	HitChannel string
}

// handleTraeFrame 处理一帧 Trae 私有 SSE
//
// 三件事必须都做，顺序不能反：
//  1. 入向转换（私有 SSE → 标准 chat 帧）
//  2. 指标采集（finish_reason / tool_calls / usage）——**不能 continue 跳过**
//  3. 复读检测（正文 + 思维链）
//
// 第 2 步的历史教训（2026-11-27）：此前这里直接 continue，绕过了
// collectFrameMetrics / scanChatFrames，于是 Trae 源的 finish_reason 恒为
// NULL、tool_calls_count 恒为 0。表现是「Trae 源的工具调用在日志里完全
// 看不见」，排查时误判成「模型不肯调工具」。
func handleTraeFrame(conv *TraeStreamConverter, line string, out *StreamOutcome,
	meta *streamMeta, frSeen *bool, repDet *RepetitionDetector) traeFrameResult {

	converted := conv.Feed(line)
	if converted == "" {
		return traeFrameResult{}
	}

	// 指标采集：转换器吐出的是标准 chat 帧，与 chat 路径同构，复用同一套扫描
	for _, convLine := range strings.Split(converted, "\n") {
		convLine = strings.TrimSpace(convLine)
		if !strings.HasPrefix(convLine, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(convLine, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}
		var frame map[string]any
		if json.Unmarshal([]byte(payload), &frame) == nil {
			collectFrameMetrics(frame, out)
		}
		if scan := scanChatFrames(convLine, meta); scan.FrSeen {
			*frSeen = true
		}
	}

	// 复读检测：喂转换后的 chat 帧（与 chat 路径同一份检测逻辑）
	if repDet != nil && repDet.FeedFrame(converted) {
		return traeFrameResult{Conv: converted, Fired: true, HitChannel: repDet.HitChannel()}
	}
	return traeFrameResult{Conv: converted}
}
