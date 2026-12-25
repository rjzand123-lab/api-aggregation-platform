// 管理端上下文/思考诊断接口（阶段 5，只读）：context_diag_detail 单请求诊断（估算/思考/裁剪/预算），
// context_diag_stats 估算值 vs 真实 Usage 误差统计。不输出敏感凭据，原文仅给脱敏后的 raw_requests。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// adminContext 上下文诊断路由分发。
func (s *Server) adminContext(w http.ResponseWriter, r *http.Request, route string, _ *session) {
	switch route {
	case "context_diag_detail":
		s.adminContextDiagDetail(w, r)
	case "context_diag_stats":
		s.adminContextDiagStats(w, r)
	default:
		apiErr(w, "未知接口", 404)
	}
}

// adminContextDiagDetail 单请求上下文/思考诊断；include_raw=1 时附脱敏原文。
func (s *Server) adminContextDiagDetail(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	rid := strings.TrimSpace(q.Get("request_id"))
	if rid == "" {
		apiErr(w, "请提供 request_id", 400)
		return
	}
	if len(rid) > 64 {
		apiErr(w, "request_id 过长", 400)
		return
	}
	if s.App == nil {
		apiErr(w, "服务未就绪", 503)
		return
	}
	out := s.App.ContextDiagByRequestID(rid)
	if q.Get("include_raw") == "1" {
		if raw, ok := s.App.RawRequestDiag(rid); ok {
			out["raw_request"] = raw
		}
	}
	apiOK(w, out)
}

// adminContextDiagStats 估算误差统计（按天窗口）。
func (s *Server) adminContextDiagStats(w http.ResponseWriter, r *http.Request) {
	days := app.AtoiSafe(r.URL.Query().Get("days"))
	if days <= 0 {
		days = 7
	}
	if days > 90 {
		days = 90
	}
	if s.App == nil {
		apiErr(w, "服务未就绪", 503)
		return
	}
	apiOK(w, s.App.ContextEstimatorErrorStats(days))
}
