// 管理端：用户绑定的上游密钥（贡献归属）查看 / 解绑 / 手工绑定（2026-11-27）。
//
// 需求原话：「专享需要在对应用户的那个位置去设置密钥绑定或者说账号绑定」。
//
// ## 为什么需要它
//
// 贡献审核通过时会自动写 source_key_owners（见 contrib_review.go），但管理端
// **没有任何界面能看到或修改这个关系**。于是：
//
//	· 管理员看不出「这个用户到底绑了哪几个上游账号」
//	· 上游账号失效但定时扫描没覆盖到（如密钥被上游静默作废）时无法手工解绑
//	· 历史上直接建源的老用户无法补绑（他们的密钥在 source_keys 里，没有归属行）
//
// ## 权限
//
// 全部走管理端路由（adminapi 白名单 + 会话校验），且只操作
// source_key_owners 一张表，不触碰密钥明文。
//
// 解绑是**软解绑**（status=0），不删行：保留历史便于对账与申诉，
// 且同一把密钥被重新贡献时可直接复用那一行（见 UpsertKeyOwner）。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// adminUserBinding 用户绑定密钥的路由分发
//
// route：
//
//	user_bindings      列出某用户绑定的上游密钥（含源名/掩码/状态）
//	user_binding_del   解除一条绑定（软解绑）
//	user_binding_add   手工绑定：把某源下的一把密钥归属给该用户
func (s *Server) adminUserBinding(w http.ResponseWriter, r *http.Request, route string) {
	switch route {
	case "user_bindings":
		s.adminUserBindingsList(w, r)
	case "user_binding_del":
		s.adminUserBindingDelete(w, r)
	case "user_binding_add":
		s.adminUserBindingAdd(w, r)
	}
}

// adminUserBindingsList 列出某用户绑定的上游密钥
//
// 只返回掩码与元信息，**不返回密钥值**（明文与密文都不返回）：
// 这个界面的用途是「确认绑了谁」，不是「看密钥」。
func (s *Server) adminUserBindingsList(w http.ResponseWriter, r *http.Request) {
	uid := atoiOr(strings.TrimSpace(r.URL.Query().Get("user_id")), 0)
	if uid <= 0 {
		apiErr(w, "缺少 user_id", 400)
		return
	}
	rows, err := s.App.DB.Query(
		`SELECT o.id, o.source_id, o.source_key_id, o.reward_plan, o.status,
		        COALESCE(s.name, '') AS source_name,
		        COALESCE(s.base_url, '') AS base_url,
		        COALESCE(s.tier, 0) AS tier,
		        COALESCE(k.note, '') AS key_note,
		        COALESCE(k.enabled, 0) AS key_enabled,
		        DATE_FORMAT(o.created_at, '%Y-%m-%d %H:%i') AS created_at,
		        DATE_FORMAT(o.revoked_at, '%Y-%m-%d %H:%i') AS revoked_at,
		        COALESCE(o.revoke_reason, '') AS revoke_reason
		 FROM source_key_owners o
		 LEFT JOIN api_sources s ON s.id = o.source_id
		 LEFT JOIN source_keys k ON k.id = o.source_key_id
		 WHERE o.owner_user_id = ?
		 ORDER BY o.status DESC, o.id DESC`, uid)
	if err != nil {
		apiErr(w, "查询失败", 500)
		return
	}
	items := make([]map[string]any, 0, len(rows))
	for _, x := range rows {
		st := intOfAny(x, "status")
		items = append(items, map[string]any{
			"id":            intOfAny(x, "id"),
			"source_id":     intOfAny(x, "source_id"),
			"source_key_id": intOfAny(x, "source_key_id"),
			"source_name":   strOf(x, "source_name"),
			"base_url":      strOf(x, "base_url"),
			"tier":          intOfAny(x, "tier"),
			"tier_name":     app.TierName(intOfAny(x, "tier")),
			"key_note":      strOf(x, "key_note"),
			"key_enabled":   intOfAny(x, "key_enabled"),
			"reward_plan":   intOfAny(x, "reward_plan"),
			"status":        st,
			"active":        st == 1,
			"created_at":    strOf(x, "created_at"),
			"revoked_at":    strOf(x, "revoked_at"),
			"revoke_reason": strOf(x, "revoke_reason"),
		})
	}
	apiOK(w, map[string]any{"items": items})
}

// adminUserBindingDelete 解除一条绑定（软解绑）
//
// body: { id }  —— source_key_owners.id
func (s *Server) adminUserBindingDelete(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	id := appInt(body, "id")
	if id <= 0 {
		apiErr(w, "参数错误", 400)
		return
	}
	// 先确认这条绑定存在且生效中：对不存在/已解绑的 id 返回 200
	// 会让管理员以为解绑成功了（静默失败）。
	row, qerr := s.App.DB.QueryRow(
		"SELECT source_key_id, status FROM source_key_owners WHERE id = ? LIMIT 1", id)
	if qerr != nil || row == nil {
		apiErr(w, "绑定记录不存在", 404)
		return
	}
	if intOfAny(row, "status") != 1 {
		apiErr(w, "该绑定已解除", 400)
		return
	}
	reason := strings.TrimSpace(strOf(body, "reason"))
	if reason == "" {
		reason = "管理员手工解除"
	}
	if err := s.App.RevokeKeyOwner(intOfAny(row, "source_key_id"), reason); err != nil {
		apiErr(w, "解除失败", 500)
		return
	}
	apiOK(w, map[string]any{"id": id})
}

// adminUserBindingAdd 手工绑定：把某源下的一把密钥归属给某用户
//
// body: { user_id, source_id, source_key_id, reward_plan }
//
// 用途：
//   - 补绑历史上直接建源、没走贡献流程的账号
//   - 贡献审核通过后归属被误解除时恢复
//
// 校验：源与密钥必须存在，且密钥必须**属于该源**（防止把 A 源的密钥
// 绑到 B 源上——那会让「用自己账号免费调」的判定对着错误的源生效）。
func (s *Server) adminUserBindingAdd(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	uid := appInt(body, "user_id")
	sourceID := appInt(body, "source_id")
	keyID := appInt(body, "source_key_id")
	if uid <= 0 || sourceID <= 0 || keyID <= 0 {
		apiErr(w, "user_id / source_id / source_key_id 均为必填", 400)
		return
	}
	// 回报方案白名单（与贡献提交一致）
	plan := appInt(body, "reward_plan")
	if plan != app.RewardPlanA && plan != app.RewardPlanB {
		plan = app.RewardPlanA
	}
	// 用户必须存在
	if row, e := s.App.DB.QueryRow("SELECT id FROM users WHERE id = ? LIMIT 1", uid); e != nil || row == nil {
		apiErr(w, "用户不存在", 404)
		return
	}
	// 密钥必须存在且属于该源（越权/错绑防护）
	krow, kerr := s.App.DB.QueryRow(
		"SELECT source_id FROM source_keys WHERE id = ? LIMIT 1", keyID)
	if kerr != nil || krow == nil {
		apiErr(w, "密钥不存在", 404)
		return
	}
	if intOfAny(krow, "source_id") != sourceID {
		apiErr(w, "该密钥不属于指定源", 400)
		return
	}
	// 一把密钥只能归属一个用户：已被别人绑定时明确拒绝，
	// 不做「静默改绑」——那会让原贡献者的权益无声消失。
	if orow, e := s.App.DB.QueryRow(
		"SELECT owner_user_id, status FROM source_key_owners WHERE source_key_id = ? LIMIT 1", keyID); e == nil && orow != nil {
		if intOfAny(orow, "status") == 1 && intOfAny(orow, "owner_user_id") != uid {
			apiErr(w, "该密钥已归属其他用户，请先解除原绑定", 409)
			return
		}
	}
	if err := s.App.UpsertKeyOwner(sourceID, keyID, uid, plan); err != nil {
		apiErr(w, "绑定失败", 500)
		return
	}
	apiOK(w, map[string]any{"user_id": uid, "source_id": sourceID, "source_key_id": keyID})
}
