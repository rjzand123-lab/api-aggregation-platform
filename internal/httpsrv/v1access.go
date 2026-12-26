// 阶段 7 T7.5/T7.6：/v1 前置访问控制（IP 白/黑名单、模型权限、源权限）。
// 接入点：handleV1 在鉴权后跑第 1/2 步（IP 黑→白，非数据面路由同样受约束）；
// handleV1Pipeline 在选源后跑第 4/5 步（模型→源）。
// 第 3/6/7 步（启用/日限额、并发、RPM/TPM）在 auth.go 与 v1limits.go。
// 拒绝口径：403 + 对应 error.type，在调用上游之前结束：不建占位日志、不扣费。
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
)

// v1AccessIPDeny 第 1/2 步：IP 黑名单 → IP 白名单（handleV1 在路由分发前调用）。
// 真实 IP 只认 ResolveIPInfo 的 Final（信任边界走 ResolveClientIP：
// 只有来源网段受信才采信代理头），**不得**自己读 X-Forwarded-For，
// 否则伪造头就能绕过白名单（T7.18 的越权用例）。
// 返回 true 表示已写出 403 错误响应，调用方应立即 return。
func (s *Server) v1AccessIPDeny(w http.ResponseWriter, r *http.Request, route string, c *app.Client) bool {
	if c == nil || c.Key == nil {
		return false
	}
	reason := app.KeyAccessIP(c.Key, v1ClientIP(r, s))
	if reason == "" {
		return false
	}
	writeV1AccessError(w, route, reason)
	return true
}

// v1AccessModelDeny 第 4 步：模型权限（allowed_models；空则回退 key_tiers 既有逻辑）。
//
// anthropic 决定错误形状（/v1/messages 走 Anthropic 信封，其余走 OpenAI）。
// 返回 true 表示已写出 403 model_forbidden。哨兵模型（SENTINEL:/v1/models
// 这类本地应答）跳过——它们根本不会被发往上游。
func (s *Server) v1AccessModelDeny(w http.ResponseWriter, r *http.Request, c *app.Client, model string, anthropic bool) bool {
	if c == nil || c.Key == nil || model == "" || isSentinelModel(model) {
		return false
	}
	reason := app.KeyAccessModel(c.Key, model)
	if reason == "" {
		return false
	}
	writeV1AccessErrorShape(w, anthropic, reason)
	return true
}

// v1AccessSourceDeny 第 5 步：源权限（allowed_sources；空=不限）。
//
// 在选源拿到具体源之后、预处理与转发之前判定：拒绝即结束请求，
// 该源不会被真正调用，也不会产生计费（与既有选源失败同一收尾路径）。
func (s *Server) v1AccessSourceDeny(w http.ResponseWriter, r *http.Request, c *app.Client, src map[string]any, anthropic bool) bool {
	if c == nil || c.Key == nil {
		return false
	}
	reason := app.KeyAccessSource(c.Key, srcIDOf(src))
	if reason == "" {
		return false
	}
	writeV1AccessErrorShape(w, anthropic, reason)
	return true
}

// v1ClientIP 本次请求的**唯一**客户端 IP 口径（与限速/日志同源）。
//
// 优先取 handleV1 放进 ctx 的 IPInfo.Final（已经过 ResolveIPInfo；
// 测试或直接调用 handleV1Pipeline 的路径没有 ctx 快照时，退回现算一次
// ResolveIPInfo，保证两条路径口径一致、都不读裸 X-Forwarded-For）。
func v1ClientIP(r *http.Request, s *Server) string {
	if r != nil {
		if info := app.IPInfoFrom(r.Context()); info.Final != "" {
			return info.Final
		}
		if s != nil && s.App != nil {
			return app.ResolveIPInfo(r.Header, r.RemoteAddr, s.App).Final
		}
	}
	return ""
}

// srcIDOf 源行里的 api_sources.id（取不到返回 0，由判定层按白名单保守处理）
func srcIDOf(src map[string]any) int {
	if src == nil {
		return 0
	}
	return intOfAny(src, "id")
}

// isSentinelModel 是否是内部哨兵模型名（如 SENTINEL:/v1/models）。
//
// 哨兵不是真实模型：它只走「列表/配额」这类本地应答，永远不会发往上游，
// 因此不该被 allowed_models 拦下（否则用户连 /v1/models 都调不了）。
func isSentinelModel(model string) bool {
	return len(model) >= 9 && model[:9] == "SENTINEL:"
}

// writeV1AccessError 按路由写 403（/v1/messages* → Anthropic，其余 OpenAI）。
func writeV1AccessError(w http.ResponseWriter, route, reason string) {
	writeV1AccessErrorShape(w, route == "/messages" || route == "/messages/count_tokens", reason)
}

// writeV1AccessErrorShape 按入站协议形状写 403：Anthropic 用 Anthropic 信封
// （顶层 type=error），其余用 OpenAI 的 error 信封。
func writeV1AccessErrorShape(w http.ResponseWriter, anthropic bool, reason string) {
	msg, typ := v1AccessMessage(reason)
	if anthropic {
		anthropicAPIError(w, http.StatusForbidden, msg, typ)
		return
	}
	clientAPIError(w, msg, http.StatusForbidden, typ)
}

// v1AccessMessage 原因码 → 对外文案（可操作：告诉调用方下一步怎么做）
func v1AccessMessage(reason string) (msg, typ string) {
	switch reason {
	case app.KeyAccessIPBlocked:
		return "该 API 密钥的 IP 黑名单命中当前来源地址，请求已被拒绝。" +
			"请到「密钥」页检查该密钥的 IP 黑名单配置", reason
	case app.KeyAccessIPNotAllowed:
		return "当前来源地址不在该 API 密钥的 IP 白名单内，请求已被拒绝。" +
			"请到「密钥」页把当前出口 IP 加入白名单，或改用不需要白名单的密钥", reason
	case app.KeyAccessModelForbidden:
		return "该 API 密钥未被授权调用此模型，请求已被拒绝（未发送给上游）。" +
			"请到「密钥」页调整该密钥的可用模型，或换用密钥档位允许的模型", reason
	case app.KeyAccessSourceForbidden:
		return "该 API 密钥未被授权使用本次请求所需的 API 源，请求已被拒绝（未发送给上游）。" +
			"请到「密钥」页调整该密钥的允许源、换用其它模型，或联系管理员", reason
	}
	return "该 API 密钥的访问控制拒绝了本次请求", reason
}
