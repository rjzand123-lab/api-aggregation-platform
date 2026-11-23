// 用户端「额外额度」与「等级结算说明」的只读视图。
//
// 与 adminusergrant.go 的区别：那个是管理端（可写、含内部字段），
// 这里只做只读展示，且**刻意不暴露**内部 id、原始枚举值等运维信息。
//
// 自用模式（self_use_mode）下的处理：
//   - 额外额度与「折扣/结算」本质是付费运营概念，自用模式下不展示
//   - 但接口不能 404（前端 me 路由是核心接口，整个 404 会让页面挂掉），
//     因此返回 enabled=false 的空壳，前端按「无此项」渲染
//
// 这样即使后续在公开模式新增了更多运营字段，自用模式只需在这里返回空壳，
// 不需要改前端页面结构，满足「切换自用模式后依旧能处理新增的那部分」。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
	"aiapigo/internal/app/usergrant"
)

// selfGrantView 用户端看到的额外额度（只读、脱敏）
func (s *Server) selfGrantView(r *http.Request, uid int) map[string]any {
	empty := map[string]any{
		"exists":      false,
		"tier_names":  "",
		"token_limit": 0,
		"token_used":  0,
		"token_remain": 0,
		"unlimited":   false,
		"percent":     0,
		"expire_at":   "",
		"status":      "none",
		"status_name": "",
		"deduct_name": "",
	}
	// 自用模式：整块不展示（返回空壳，前端自然不渲染）
	if s.selfUseShrink(r) {
		return empty
	}
	g := s.App.UserGrant(uid)
	if g == nil || !g.Enabled {
		return empty
	}
	expired := g.Expired(s.App.Now())
	remain := g.RemainingTokens()
	pct := 0
	if g.TokenLimit > 0 {
		used := g.TokenUsed
		if used > g.TokenLimit {
			used = g.TokenLimit
		}
		pct = int(used * 100 / g.TokenLimit)
	}
	status, statusName := "active", "生效中"
	switch {
	case expired:
		status, statusName = "expired", "已过期"
	case g.Exhausted():
		status, statusName = "exhausted", "已用尽"
	}
	return map[string]any{
		"exists":      true,
		"tier_names":  usergrant.MaskTierNames(g.TierMask),
		"token_limit": g.TokenLimit,
		"token_used":  g.TokenUsed,
		"token_remain": remain,
		"unlimited":   g.Unlimited(),
		"percent":     pct,
		"expire_at":   g.ExpireAt,
		"status":      status,
		"status_name": statusName,
		"deduct_name": usergrant.DeductModeName(g.DeductMode),
	}
}

// levelBillingDoc 等级结算机制说明（用户端「我的」页文档用）
//
// 全部数值由后端下发，前端不硬编码：调倍率时只改 usergrant/level.go 一处。
func (s *Server) levelBillingDoc(r *http.Request) map[string]any {
	if s.selfUseShrink(r) {
		// 自用模式没有「等级/计费」概念，返回空壳让前端整块跳过
		return map[string]any{"enabled": false}
	}
	names := []string{
		app.LevelName(0), app.LevelName(1), app.LevelName(2),
		app.LevelName(3), app.LevelName(4),
	}
	return map[string]any{
		"enabled": true,
		"levels":  usergrant.LevelFactorNames(names),
		"notes": []string{
			"折扣仅对「调用超出自身等级档位的模型」生效，调用自己档位内的模型按原价结算。",
			"价格按模型原价乘以等级折扣；高峰/空闲时段分别按各自的时段单价计算。",
			"若同时持有额外额度，等级折扣与额外额度折扣取**较低者**，不叠加相乘。",
		},
		"peak_hours": "工作日 09:00-12:00、14:00-18:00 为高峰时段；周末与法定节假日全天空闲时段。",
	}
}

// apiErrorDocs 错误码解释表（用户端展示用）
//
// 为什么由后端下发：错误码是后端产生的，前端硬编码一份说明必然漂移
// （新增错误码时前端不知道，用户只看到一个陌生 code）。这里作为唯一来源，
// 前端渲染成表格即可。
//
// 覆盖范围：本项目实际会返回给客户端的全部错误码（含 OpenAI 兼容类型名）。
func (s *Server) apiErrorDocs() []map[string]any {
	return []map[string]any{
		{"code": 400, "type": "invalid_request_error", "msg": "请求体不合法或缺少必填字段（如 messages 为空、JSON 解析失败）"},
		{"code": 401, "type": "invalid_api_key", "msg": "密钥无效、已被删除，或所属用户已被禁用"},
		{"code": 402, "type": "insufficient_user_quota", "msg": "账户余额不足，请充值后再试"},
		{"code": 403, "type": "quota_exceeded", "msg": "密钥累计消费已达封顶，或该模型超出当前等级/额外额度权限"},
		{"code": 403, "type": "model_not_allowed", "msg": "当前密钥档位无权调用该模型"},
		{"code": 404, "type": "model_not_found", "msg": "模型不存在或未在任何可用源上配置"},
		{"code": 429, "type": "rate_limit_exceeded", "msg": "已达今日请求上限，或上游限流（稍后自动恢复）"},
		{"code": 500, "type": "internal_error", "msg": "服务端内部错误，可稍后重试"},
		{"code": 502, "type": "upstream_error", "msg": "上游返回异常，已自动尝试其它源仍失败"},
		{"code": 503, "type": "no_source_available", "msg": "没有可用的 API 源（可能全部禁用、限流或额度耗尽）"},
		{"code": 504, "type": "upstream_timeout", "msg": "上游响应超时"},
	}
}

// userDocs 用户文档：等级结算机制 + 错误码解释
//
// 需求：这两份说明「用户登录之后才能看」——放首页等于对未注册访客
// 公开运营规则，而登录后看则能结合该用户自己的等级给出针对性说明。
//
// 自用模式：整块返回 enabled=false（自用场景没有等级与计费概念）。
func (s *Server) userDocs(w http.ResponseWriter, r *http.Request) {
	billing := s.levelBillingDoc(r)
	resp := map[string]any{
		"billing": billing,
		"errors":  s.apiErrorDocs(),
	}
	// 自用模式下错误码仍有意义（用户仍会拿到 4xx/5xx），但等级结算没有
	if enabled, _ := billing["enabled"].(bool); !enabled {
		resp["billing"] = map[string]any{"enabled": false}
	}
	apiOK(w, resp)
}

// annotateExtraGrant 在响应头里标注「本次调用是否用到了额外额度、额度还剩多少」
//
// 需求（2026-11-24）：额度耗尽**不要中断用户现有请求**，但必须给出说明。
// 因此这里只加响应头，绝不改状态码、不改响应体、不阻断转发：
//
//	X-Extra-Grant-Used      本次是否用到了额外额度（1/0）
//	X-Extra-Grant-Remain    额外额度剩余 token（-1 = 不限量；无额度时不设该头）
//	X-Extra-Grant-Status    额度状态：active / exhausted / expired / off
//	X-Extra-Grant-Notice    给客户端看的可读提示（仅在非 active 或本次用到时出现）
//
// 为什么用响应头而不是响应体字段：本项目同时服务 OpenAI / Anthropic /
// Responses 三种协议，往 body 里塞自定义字段会被严格客户端判为非法响应；
// 而响应头对任何客户端都是安全的附加信息，且流式响应也能带上。
func (s *Server) annotateExtraGrant(w http.ResponseWriter, c *app.Client, src map[string]any) {
	if c == nil || c.UserID == nil || *c.UserID <= 0 {
		return
	}
	g := s.App.UserGrant(*c.UserID)
	if g == nil {
		return
	}
	// 本次是否真的用到了额外额度（看实际选中的源档位）
	usedExtra := s.App.UsedExtraTier(c, intOfAny(src, "id"))
	if usedExtra {
		w.Header().Set("X-Extra-Grant-Used", "1")
	} else {
		w.Header().Set("X-Extra-Grant-Used", "0")
	}

	status := "active"
	notice := ""
	expired := g.Expired(s.App.Now())
	switch {
	case !g.Enabled:
		status = "off"
		notice = "额外额度已停用，已回落到原等级档位"
	case expired:
		status = "expired"
		notice = "额外额度已过期，已回落到原等级档位"
	case g.Exhausted():
		status = "exhausted"
		notice = "额外额度已用尽，已回落到原等级档位；如需继续使用高档模型请联系管理员"
	default:
		// 生效中：剩余量很少时提前提醒（避免「突然不能用」的困惑）
		if rem := g.RemainingTokens(); rem >= 0 {
			w.Header().Set("X-Extra-Grant-Remain", itoa64(rem))
			// 剩余不足 5% 时给提示
			if g.TokenLimit > 0 && rem*100 < g.TokenLimit*5 {
				notice = "额外额度即将用尽（剩余 " + itoa64(rem) + " token）"
			}
		} else {
			w.Header().Set("X-Extra-Grant-Remain", "-1")
		}
	}
	w.Header().Set("X-Extra-Grant-Status", status)
	if notice != "" {
		// 中文提示不能直接放 header（HTTP 头只允许 ASCII）：
		// 这里做 URL 编码，客户端可按需解码；不解码也不会导致请求失败。
		w.Header().Set("X-Extra-Grant-Notice", urlEncode(notice))
	}
}

// urlEncode 把中文提示编码成可安全放进 HTTP 头的 ASCII 串
func urlEncode(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte("0123456789ABCDEF"[c>>4])
		b.WriteByte("0123456789ABCDEF"[c&0x0F])
	}
	return b.String()
}

// itoa64 int64 → 十进制字符串
func itoa64(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [24]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
