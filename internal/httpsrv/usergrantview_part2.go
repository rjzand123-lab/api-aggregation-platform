// 本文件由 usergrantview.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
	"strings"
)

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
