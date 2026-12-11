// 本文件由 usergrantview.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
	"strings"
	"time"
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
	gs := s.App.UserGrantSet(*c.UserID)
	if gs.Len() == 0 {
		return
	}
	// 本次是否真的用到了额外额度（看实际选中的源档位）
	usedExtra := s.App.UsedExtraTier(c, intOfAny(src, "id"))
	if usedExtra {
		w.Header().Set("X-Extra-Grant-Used", "1")
	} else {
		w.Header().Set("X-Extra-Grant-Used", "0")
	}

	now := s.App.Now()
	agg := gs.Aggregate(now)
	status := "active"
	notice := ""
	if agg == nil {
		// 全部批次都失效：区分「过期」与「用尽」给用户看
		anyEnabled, anyUnexpired := false, false
		for _, g := range gs.Grants {
			if g == nil {
				continue
			}
			if g.Enabled {
				anyEnabled = true
				if !g.Expired(now) {
					anyUnexpired = true
				}
			}
		}
		switch {
		case !anyEnabled:
			status = "off"
			notice = "额外额度已停用，已回落到原等级档位"
		case !anyUnexpired:
			status = "expired"
			notice = "额外额度已过期，已回落到原等级档位"
		default:
			status = "exhausted"
			notice = "额外额度已用尽，已回落到原等级档位；如需继续使用高档模型请联系管理员"
		}
	} else {
		// 生效中：剩余量很少时提前提醒（避免「突然不能用」的困惑）
		if rem := gs.RemainingTokens(now); rem >= 0 {
			w.Header().Set("X-Extra-Grant-Remain", app.Itoa64(rem))
			// 剩余不足 5% 时给提示（按各有效批次上限之和算基准）
			if total := gs.TotalLimit(now); total > 0 && rem*100 < total*5 {
				notice = "额外额度即将用尽（剩余 " + app.Itoa64(rem) + " token）"
			}
		} else {
			w.Header().Set("X-Extra-Grant-Remain", "-1")
		}
		// 谷价版在高峰时段不可用、本次没走包（走了余额或拒绝）时，必须
		// 明确告诉用户原因——否则他白天调用失败或扣了余额，只会以为是
		// 额度包坏了。判据与扣减侧同源（BillingIsPeak + 是否持有谷价包）。
		if agg != nil && s.App.BillingIsPeak(nil) && s.App.HasUsableValleyOnly(*c.UserID, now) {
			notice = "谷价版额度包在高峰时段不可用，本次调用已按量计费（从余额扣除）；请谷时再使用额度包"
			status = "valley_peak"
		}
		// 有批次即将到期时也提醒：这是多批次后新增的信息，
		// 用户需要知道「哪一份先失效」才不会觉得额度凭空变少
		if earliest := gs.EarliestExpire(now); earliest != "" && notice == "" {
			if t, err := time.ParseInLocation("2006-01-02 15:04:05", earliest, now.Location()); err == nil {
				if d := t.Sub(now); d > 0 && d < 72*time.Hour {
					notice = "有一份额外额度将在 " + earliest + " 到期"
				}
			}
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
