// Trae 单账号可用性测试路由（trae_test_account）
//
// 从 adminrelay_part3.go 独立成文件：那条路由集已有 150+ 行，而本路由
// 的职责（解析入参 → 真跑一次对话 → 组装可读结果）与其它探活路由不同，
// 且它是**唯一会真实消耗额度的 Trae 管理接口**，单独放便于审计。
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
)

// adminRelayTraeTestAccount 用指定模型真实测一个账号能否产出内容
//
// 入参：
//
//	credential 或 source_id  凭据来源（与其它 relay 路由一致）
//	account_key              可选，仅用于日志/回显，不参与凭据解析
//	model                    必填，要测的模型名（前端从勾选列表里挑）
//
// 返回（无论成败都给出可读说明）：
//
//	ok / model / ms / reply / reason / error_code / http
//
// 与 trae_probe 的区别见 internal/app/trae_test_account.go 文件头。
func (s *Server) adminRelayTraeTestAccount(w http.ResponseWriter, r *http.Request) {
	_, plain, msg := s.relayCredential(r)
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	cred := app.TraeParseCredential(plain)
	if cred == nil {
		apiErr(w, "Trae 凭据不完整：需要 token / gateway / appId", 400)
		return
	}

	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	model := strOf(body, "model")
	if model == "" {
		apiErr(w, "未指定模型：请先在模型列表里勾选至少一个模型", 400)
		return
	}

	res := s.App.TraeTestAccount(cred, model)
	out := map[string]any{
		"ok":         res.OK,
		"model":      res.Model,
		"ms":         res.Ms,
		"reply":      res.Reply,
		"reason":     res.Reason,
		"error_code": res.ErrCode,
		"http":       res.HTTPCode,
	}
	// 测试本身成功执行即返回 200，可用性由 ok 字段表达——
	// 否则前端拿到 4xx 还要从错误体里反解，容易把"账号不可用"误当成"接口出错"。
	apiOK(w, out)
}
