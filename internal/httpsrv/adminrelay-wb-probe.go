// WorkBuddy 模型测速（wb_model_tps）与可用性探针（wb_model_probe）路由分支。
// 凭据解析与归属校验复用 wb_probe_effort 的做法：内联 credential 或 source_id。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// workbuddyProbeCredential 从请求体解析 WorkBuddy 凭据与模型名（管理端/用户端共用）。
func (s *Server) workbuddyProbeCredential(r *http.Request, ownerUID ...int) (cred *app.WorkBuddyCred, model string, msg string) {
	var body map[string]any
	if m := decodeBodyInto(r, &body); m != "" {
		return nil, "", m
	}
	model = strings.TrimSpace(strOf(body, "model"))
	if model == "" {
		return nil, "", "缺少模型名"
	}
	plain := strings.TrimSpace(strOf(body, "credential"))
	if plain == "" {
		if sid := appInt(body, "source_id"); sid > 0 {
			if uid := uidOf(ownerUID); uid > 0 {
				if _, ok := s.relaySourceFor(sid, uid); !ok {
					return nil, "", "渠道不存在或无权操作"
				}
			}
			row, err := s.App.DB.QueryRow(
				"SELECT key_value FROM source_keys WHERE source_id = ? AND enabled = 1 ORDER BY id ASC LIMIT 1", sid)
			if err != nil || row == nil {
				return nil, "", "该源没有可用的上游凭据"
			}
			plain = s.App.KeyDecrypt(strOf(row, "key_value"))
			if plain == "" {
				return nil, "", "凭据解密失败（.keys/enc.key 不可用或数据损坏）"
			}
		}
	}
	if plain == "" {
		return nil, "", "缺少凭据：请提供 credential（凭据 JSON）或 source_id（已保存的源）"
	}
	c := app.WorkBuddyParseCredential(plain)
	if c == nil {
		return nil, "", "凭据无法解析，请重新登录或粘贴凭据 JSON"
	}
	return c, model, ""
}

// adminRelayWbModelTps wb_model_tps 路由分支：测模型输出速度。
func (s *Server) adminRelayWbModelTps(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	cred, model, msg := s.workbuddyProbeCredential(r, ownerUID...)
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	tps := s.App.WorkBuddyMeasureTps(cred, model)
	if uidOf(ownerUID) > 0 && !tps.OK {
		tps.Message = "测速失败，请检查凭据或稍后重试"
	}
	apiOK(w, tps)
}

// adminRelayWbModelProbe wb_model_probe 路由分支：判断模型当前是否可用。
func (s *Server) adminRelayWbModelProbe(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	cred, model, msg := s.workbuddyProbeCredential(r, ownerUID...)
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	res := s.App.WorkBuddyProbeModel(cred, model)
	if uidOf(ownerUID) > 0 && !res.OK {
		res.Message = "检测失败，请检查凭据或稍后重试"
	}
	apiOK(w, res)
}
