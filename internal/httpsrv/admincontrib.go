// 管理端：贡献审核与源评级（route=contrib_* / source_rating_*）。
//
// 安全要点：
//   - 列表接口只返回密钥掩码，**永不返回明文或密文**
//   - 审核动作需管理员身份（由 adminapi 的路由白名单 + 会话校验保证）
//   - 评级写库前校验取值（S/A/B/C/D）
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// adminContrib 管理端贡献相关路由分发
//
// route：
//
//	contrib_list          列出申请（status=-1 全部 / 0 待审 / 1 通过 / 2 拒绝）
//	contrib_approve       审核通过（自动建源/绑密钥）
//	contrib_reject        审核拒绝
//	source_rating_list    列出源评级
//	source_rating_set     设置源评级
func (s *Server) adminContrib(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	// 操作者名：用于审核留痕（谁通过的、谁拒绝的）
	operator := contribOperator(sess)
	switch route {
	case "contrib_list":
		s.adminContribList(w, r)
	case "contrib_approve":
		s.adminContribApprove(w, r, operator)
	case "contrib_reject":
		s.adminContribReject(w, r, operator)
	case "source_rating_list":
		s.adminSourceRatingList(w, r)
	case "source_rating_set":
		s.adminSourceRatingSet(w, r, operator)
	}
}

// contribOperator 取审核/评级留痕用的操作者名
//
// 抽成函数是为了让「单条保存」与「批量保存」（admincontrib-bulk.go）
// 用同一套取值规则：两处各写一份必然漂移，留痕字段就会出现
// 「单条保存记 admin、批量保存记空」这种不一致。
func contribOperator(sess *session) string {
	if sess != nil && sess.Name != "" {
		return sess.Name
	}
	return "admin"
}

// atoiOr 解析整数，失败返回默认值
func atoiOr(s string, def int) int {
	n := 0
	neg := false
	started := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == ' ' {
			if started {
				break
			}
			continue
		}
		if c == '-' && !started {
			neg = true
			started = true
			continue
		}
		if c < '0' || c > '9' {
			return def
		}
		started = true
		n = n*10 + int(c-'0')
	}
	if !started {
		return def
	}
	if neg {
		n = -n
	}
	return n
}

// adminContribList 申请列表（只含掩码）
func (s *Server) adminContribList(w http.ResponseWriter, r *http.Request) {
	status := -1
	if v := r.URL.Query().Get("status"); v != "" {
		status = atoiOr(v, -1)
	}
	items := s.App.ListContribSubmissions(status, 200)
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		out = append(out, map[string]any{
			"id":              it.ID,
			"user_id":         it.UserID,
			"username":        it.Username,
			"base_url":        it.BaseURL,
			"protocol":        it.Protocol,
			"key_mask":        it.KeyMask, // 只有掩码
			"match_source_id": it.MatchSourceID,
			"upstream_kind":   it.UpstreamKind,
			"reward_plan":     it.RewardPlan,
			"status":          it.Status,
			// 自动审核通过（reviewed_by=system）单独标记：
			// 管理员需要一眼区分「程序实测通过」与「我亲手批的」，
			// 前者出问题时要优先怀疑自动判定条件，而不是自己的判断。
			"auto":        it.ReviewedBy == "system",
			"review_note": it.ReviewNote,
			"reviewed_by": it.ReviewedBy,
			"reviewed_at": it.ReviewedAt,
			"created_at":  it.CreatedAt,
		})
	}
	apiOK(w, map[string]any{
		"items": out,
		"note":  "界面只显示密钥掩码。审核通过时程序才会解密并写入上游密钥表——这是自动建源的必然要求。",
	})
}

// adminContribApprove 审核通过
func (s *Server) adminContribApprove(w http.ResponseWriter, r *http.Request, operator string) {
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
	keyID, msg := s.App.ApproveContribution(id, operator, strOf(body, "note"))
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	apiOK(w, map[string]any{"source_key_id": keyID, "message": "已通过并完成绑定"})
}

// adminContribReject 审核拒绝
func (s *Server) adminContribReject(w http.ResponseWriter, r *http.Request, operator string) {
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
	if msg := s.App.RejectContribution(id, operator, strOf(body, "reason")); msg != "" {
		apiErr(w, msg, 400)
		return
	}
	apiOK(w, map[string]any{"message": "已拒绝"})
}

// adminSourceRatingList 列出源评级（含源名，便于管理员对照）
func (s *Server) adminSourceRatingList(w http.ResponseWriter, r *http.Request) {
	rows := s.App.ListSourceRatings()
	apiOK(w, map[string]any{"items": rows, "levels": []string{"S", "A", "B", "C", "D"}})
}

// adminSourceRatingSet 设置源评级
func (s *Server) adminSourceRatingSet(w http.ResponseWriter, r *http.Request, operator string) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	sourceID := appInt(body, "source_id")
	if sourceID <= 0 {
		apiErr(w, "参数错误", 400)
		return
	}
	rating := strOf(body, "rating")
	// 白名单校验：非法评级直接拒绝，不静默回落——
	// 静默回落会让管理员以为设置成功了（实际存的是 C）
	if !isValidRating(rating) {
		apiErr(w, "评级只能是 S/A/B/C/D", 400)
		return
	}
	if err := s.App.SetSourceRating(sourceID, rating, strOf(body, "note"), operator); err != nil {
		apiErr(w, "保存失败", 500)
		return
	}
	apiOK(w, map[string]any{"source_id": sourceID, "rating": app.NormalizeRating(rating)})
}

// isValidRating 评级白名单（严格判定，不依赖 NormalizeRating 的回落）
//
// 为什么不能直接看 NormalizeRating 的结果：它对非法值**回落 C**，
// 于是 "XYZ" 会被规范化成 "C" 而误判为合法——保存动作必须严格，
// 非法输入要明确拒绝而不是悄悄存成 C。
func isValidRating(v string) bool {
	switch strings.ToUpper(strings.TrimSpace(v)) {
	case "S", "A", "B", "C", "D":
		return true
	}
	return false
}
