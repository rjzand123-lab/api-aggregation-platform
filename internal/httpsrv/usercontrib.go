// 用户端：贡献上游（route=contrib_*）。
//
// 需求（2026-11-27）：
//
//	用户填上游地址 + 密钥提交贡献；已有源自动绑定，新源待管理员审核。
//	只接受免费/限量渠道。
//
// 安全要点（与建源同一套防护）：
//   - 必须登录，user_id 只取会话里的值（不接受前端传）
//   - 地址过 SSRF 白名单
//   - 密钥入库即加密，接口永不回显明文
//   - 只返回掩码与状态
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
)

// userContrib 用户端贡献路由分发
//
// route：
//
//	contrib_submit  提交贡献
//	contrib_list    我的贡献记录
func (s *Server) userContrib(w http.ResponseWriter, r *http.Request, route string, user map[string]any) {
	uid := appInt(user, "id")
	if uid <= 0 {
		apiErr(w, "未登录", 401)
		return
	}
	switch route {
	case "contrib_submit":
		s.userContribSubmit(w, r, uid)
	case "contrib_list":
		s.userContribList(w, uid)
	}
}

// userContribSubmit 提交贡献
func (s *Server) userContribSubmit(w http.ResponseWriter, r *http.Request, uid int) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	res := s.App.SubmitContribution(app.ContribSubmitInput{
		UserID:       uid, // 只认会话身份，不接受前端传 user_id（防越权）
		BaseURL:      strOf(body, "base_url"),
		Protocol:     strOf(body, "protocol"),
		KeyValue:     strOf(body, "key_value"),
		UpstreamKind: strOf(body, "upstream_kind"),
		RewardPlan:   appInt(body, "reward_plan"),
	})
	if res.Err != "" {
		apiErr(w, res.Err, 400)
		return
	}
	out := map[string]any{"auto_bound": res.AutoBound}
	if res.AutoBound {
		out["source_id"] = res.SourceID
		out["source_key_id"] = res.SourceKeyID
		out["message"] = "已自动绑定到现有上游，权益立即生效"
	} else {
		out["submission_id"] = res.SubmissionID
		out["message"] = "已提交，等待管理员审核"
	}
	apiOK(w, out)
}

// userContribList 我的贡献记录（只含掩码，无明文）
func (s *Server) userContribList(w http.ResponseWriter, uid int) {
	rows := s.App.UserContribSubmissions(uid)
	apiOK(w, map[string]any{"items": rows})
}
