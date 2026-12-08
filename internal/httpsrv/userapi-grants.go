// 用户端「我的额度包」：查看自己持有的额外额度批次。
//
// 需求（2026-11-26）：用户后台原本完全看不到自己的额外额度包——
// 只有管理员能在用户详情里看到「这份还剩多少、什么时候到期」。
// 后果是用户遇到「高级档突然不能用了」时无从判断是自己额度用完了、
// 过期了，还是管理员收回了，只能来问。
//
// 数据来源与判定口径**完全复用**管理端 grantBatchesView（同一个
// usergrant.GrantSet + 同一套 status 判定），避免两边算出不同的「还剩多少」。
// 这里只做两件事：
//  1. 剔除管理员专属字段（remark 备注、内部 id 之外的运营信息）
//  2. 补充「当前实际生效的档位」——这是用户最需要的信息：
//     哪些档位是额度带来的、额度没了会掉回哪一档
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
	"aiapigo/internal/app/usergrant"
)

// userGrants 用户端额度包列表（route=grants，只读）
func (s *Server) userGrants(w http.ResponseWriter, r *http.Request, sess *session, user map[string]any) {
	uid := appInt(user, "id")
	if uid <= 0 {
		apiErr(w, "账号已失效，请重新登录", 401)
		return
	}
	level := appInt(user, "level")
	now := s.App.Now()

	// 复用管理端的逐批明细（含 status/percent/tier_names），保证两端口径一致
	batches := s.grantBatchesView(uid)
	// 备注是管理员的内部说明（如「活动补偿」「工单#123」），不下发用户端
	for _, b := range batches {
		delete(b, "remark")
	}

	// 当前生效的额外档位并集（只含有效批次）
	extraMask := s.App.UserExtraTierMask(uid)
	// 等级本身的档位（不含额度）——用户据此看出「哪些档是额度给的」
	baseMask := app.UserAllowedTierMask(s.App.KeyTierLevelOf(uid))

	apiOK(w, map[string]any{
		"batches": batches,
		"total":   len(batches),
		// level/base_mask：前端展示「你的等级本来可用的档位」
		"level":     level,
		"level_name": app.LevelName(level),
		"base_mask":  baseMask,
		"base_tiers": usergrant.MaskTierNames(baseMask),
		// extra_mask：额度带来的额外档位（无有效批次时为 0 = 已回落）
		"extra_mask":  extraMask,
		"extra_tiers": usergrant.MaskTierNames(extraMask),
		// effective_mask：等级 ∪ 额度 = 当前真正可调用的档位
		"effective_mask":  baseMask | extraMask,
		"effective_tiers": usergrant.MaskTierNames(baseMask | extraMask),
		// relay_allowed：是否因等级或额度而可用反代渠道
		"relay_allowed": s.App.UserRelayAllowed(uid),
		// server_now：前端算「还剩几天到期」用，避免依赖用户本机时间
		"server_now": now.Format("2006-01-02 15:04:05"),
	})
}
