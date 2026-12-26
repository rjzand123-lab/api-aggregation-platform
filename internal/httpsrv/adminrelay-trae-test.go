// 反代渠道单账号可用性测试路由（trae_test_account 及其它协议）。
// 路由名沿用旧名（前端在用），凭据校验与请求构造按协议分派，
// 执行走 app.TestSourceKey（线上同一条 attempt 出口）。详史见提交说明。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
	"aiapigo/internal/observability"
)

// adminRelayTestAccount 用指定模型真实测一个账号能否产出内容。
// 入参：credential 或 source_id（凭据来源）；protocol（源协议，缺省按源
// 记录推断）；account_key（多账号时按它精确匹配密钥）；model（要测的模型）。
// 返回 ok / model / ms / reply / reason / error_code / http。
func (s *Server) adminRelayTestAccount(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	uid := 0
	if len(ownerUID) > 0 {
		uid = ownerUID[0]
	}
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}

	// 源记录与协议：必须在凭据定位之前拿到——按 account_key 匹配账号时，
	// 派生账号标识需要协议（doubao 按 uid_tt、trae 按 userId…），协议不同算出的 key 就不同。
	sid := appInt(body, "source_id")
	if sid <= 0 {
		sid = appInt(body, "id")
	}
	// 用户端调用（uid>0）：只能测试自己的源，防止拿别人 source_id 消耗/探测账号。
	// 内联凭据（sid<=0）不读库，允许直接测试。
	if uid > 0 && sid > 0 {
		if _, ok := s.relaySourceFor(sid, uid); !ok {
			msg, code := relayErrNotFound()
			apiErr(w, msg, code)
			return
		}
	}
	src, msg := s.testRelaySource(body, sid)
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	protocol := strings.ToLower(strings.TrimSpace(strOf(src, "protocol")))
	if protocol == "" {
		protocol = strings.ToLower(strings.TrimSpace(strOf(body, "protocol")))
	}

	// 凭据：内联优先（未保存的新行），否则按 source_id 从启用密钥里定位。
	// 定位规则与 relay_credits_refresh 同口径：带 account_key 时按它精确匹配
	// （多账号渠道点第二个账号的「测试」，不能测到第一把上），否则退回第一把。
	plain := strings.TrimSpace(strOf(body, "credential"))
	var sk map[string]any
	if plain == "" {
		if sid <= 0 {
			apiErr(w, "缺少凭据：请提供 credential（凭据 JSON）或 source_id（已保存的源）", 400)
			return
		}
		// 注意这里不能用 relayCredentialWithKey：它内部会再次读 r.Body，
		// 而 body 已被本函数读过一次，再读只会拿到空。
		want := strings.TrimSpace(strOf(body, "account_key"))
		for _, k := range s.App.SourceKeysEnabled(sid) {
			p := s.App.KeyDecrypt(strOf(k, "key_value"))
			if p == "" {
				continue
			}
			if want == "" || app.RelayAccountKey(protocol, p) == want {
				plain = p
				sk = k
				break
			}
		}
		if plain == "" {
			apiErr(w, "该源没有可用的上游凭据", 400)
			return
		}
	}

	if protocol == "" {
		apiErr(w, "无法判断渠道协议：请提供 protocol 或已保存的源", 400)
		return
	}
	// 按协议校验凭据完整性（不再一律套 Trae 的规则）
	if e := app.CredentialError(protocol, plain); e != "" {
		apiErr(w, e, 400)
		return
	}

	model := strings.TrimSpace(strOf(body, "model"))
	res := s.App.TestSourceKey(src, sk, plain, model)
	s.logSourceTest(src, sk, res, observability.RequestIDFrom(r.Context()))

	out := map[string]any{
		"ok":         res.OK,
		"model":      res.Model,
		"ms":         res.MS,
		"reply":      res.Reply,
		"reason":     res.Reason,
		"error_code": res.ErrCode,
		"http":       res.HTTPCode,
	}
	// 上游原文完整返回只给管理员；用户端只拿脱敏后的 reason。
	if uid == 0 {
		out["raw_body"] = res.RawBody
	} else {
		out["reason"] = userFacingTestReason(res)
	}
	// 测试本身成功执行即返回 200，可用性由 ok 字段表达——
	// 否则前端拿到 4xx 还要从错误体里反解，容易把「账号不可用」误当成「接口出错」。
	apiOK(w, out)
}

// userFacingTestReason 用户端测试失败反馈：只给固定脱敏文案，
// 上游原文与内部诊断只保留在管理端测试结果/日志里。
func userFacingTestReason(res app.SourceTestResult) string {
	if res.HTTPCode > 0 {
		return "测试失败（HTTP " + app.Itoa(res.HTTPCode) + "），请检查凭据或稍后重试"
	}
	return "测试失败，请检查凭据或稍后重试"
}

// testRelaySource 取得要测试的反代源记录
//
// 已保存：从库里取整行（需要 base_url / models / context_budget_chars 等）。
// 未保存：用前端传来的当前配置拼内存态记录。
func (s *Server) testRelaySource(body map[string]any, sid int) (map[string]any, string) {
	if raw, ok := body["source"].(map[string]any); ok && raw != nil {
		src := map[string]any{}
		for _, k := range []string{
			"id", "name", "base_url", "protocol", "models", "model_map",
			"model_aliases", "extra_headers", "use_proxy",
			"context_budget_chars", "thinking_mode", "tier", "status",
		} {
			if v, ok := raw[k]; ok {
				src[k] = v
			}
		}
		return src, ""
	}
	if sid <= 0 {
		// 既没有内存态源也没有 source_id：仍可测（协议+凭据自带全部信息），
		// 只是拿不到 context_budget 等可选配置，按空源处理。
		return map[string]any{}, ""
	}
	src, err := s.App.DB.QueryRow("SELECT * FROM api_sources WHERE id = ?", sid)
	if err != nil || src == nil {
		return nil, "源不存在"
	}
	return src, ""
}
