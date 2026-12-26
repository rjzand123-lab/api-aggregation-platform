// 请求结束摘要的结构化日志桥接（阶段 8 T8.4）：只放数值与短串，不落提示词与错误原文。
package app

import (
	"context"

	"aiapigo/internal/observability"
)

// LogRequestStructured 按 LogParams 公开字段拼一条 request_done 结构化日志。
// component 固定 request；request_id 经 ctx 带入；敏感内容一律不进 fields。
func (a *App) LogRequestStructured(p LogParams) {
	ctx := observability.WithRequestID(context.Background(), p.RequestID)
	fields := map[string]any{
		"model":       p.Model,
		"protocol":    p.Protocol,
		"status":      p.HTTP,
		"duration_ms": p.MS,
		"success":     p.Success,
	}
	// 错误原因只记归一化短码，不落 p.Error 原文（可能含上游地址/凭据）
	reason := p.ErrorReason
	if reason == "" && !p.Success {
		reason = NormalizeErrorReason(p.Error, p.HTTP, p.ErrorSource)
	}
	if reason != "" {
		fields["error_reason"] = reason
	}
	if p.Source != nil {
		fields["source_id"] = intOf(p.Source, "id")
	}
	if p.Client != nil {
		fields["key_id"] = p.Client.KeyID
		if p.Client.UserID != nil {
			fields["user_id"] = *p.Client.UserID
		}
	}
	// LogParams 目前没有 cost 字段（由 logging_cost.go 单独回写），这里不臆造 0 值
	level := "info"
	if !p.Success {
		level = "warn"
	}
	a.StructuredLog(ctx, level, "request", "request_done", fields)
}
