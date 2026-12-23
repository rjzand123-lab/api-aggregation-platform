// WorkBuddy 权益活动路由（2026-12-23）：查询 + 领取（领取会改账号状态）。
package httpsrv

import (
	"net/http"
	"strings"
)

// adminRelayWbBenefits wb_benefits：查询当前账号的权益活动状态
func (s *Server) adminRelayWbBenefits(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	_, plain, msg := s.relayCredential(r, ownerUID...)
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	res := s.App.WorkBuddyFetchBenefits(plain)
	if !res.OK {
		apiErr(w, relayProbeUserMsg(ownerUID, res.Message), 400)
		return
	}
	apiOK(w, map[string]any{"benefits": res.Benefits, "message": relayProbeUserMsg(ownerUID, res.Message)})
}

// adminRelayWbBenefitClaim wb_benefit_claim：领取指定权益（kind=compensation|gift）
func (s *Server) adminRelayWbBenefitClaim(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	plain, _, msg := s.relayCredentialForBody(body, uidOf(ownerUID))
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	kind := strings.TrimSpace(strOf(body, "kind"))
	if kind != "compensation" && kind != "gift" {
		apiErr(w, "kind 必须是 compensation 或 gift", 400)
		return
	}
	state, msg := s.App.WorkBuddyClaimBenefit(plain, kind)
	if msg == "" {
		apiErr(w, "领取失败", 400)
		return
	}
	if state == "" {
		apiErr(w, relayProbeUserMsg(ownerUID, msg), 400)
		return
	}
	apiOK(w, map[string]any{"state": state, "message": relayProbeUserMsg(ownerUID, msg)})
}
