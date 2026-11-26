// 反代渠道单账号可用性测试路由（trae_test_account 及其它协议）。
//
// 历史：本路由最初只为 Trae 实现（trae_test_account），前端也把「账号行测试」
// 硬编码成这个 route。后果是其余 6 个反代协议点测试一律回
// 「Trae 凭据不完整：需要 token / gateway / appId」——这正是
// 「针对某个账号测试千奇百怪」的最大来源（渠道协议不同，报错却都是 Trae 的）。
//
// 2026-11-26 重做：
//   - 路由名保留 trae_test_account（前端与旧调用方仍在用，改名会静默失效）
//   - 但凭据校验与请求构造按**源协议**分派，不再假定 Trae
//   - 真正执行走 app.TestSourceKey（线上同一条 attempt 出口）
//
// 关联：internal/app/source_test_pipeline.go（执行）、
// internal/app/credential_check.go（按协议的凭据完整性校验）。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// adminRelayTestAccount 用指定模型真实测一个账号能否产出内容
//
// 入参：
//
//	credential 或 source_id  凭据来源（与其它 relay 路由一致）
//	protocol                 源协议（缺省按源记录推断；未保存的行由前端传）
//	account_key              可选，仅用于日志/回显，不参与凭据解析
//	model                    可选，要测的模型名（前端固定传该渠道第一个启用模型）
//
// 返回（无论成败都给出可读说明）：
//
//	ok / model / ms / reply / reason / error_code / http
func (s *Server) adminRelayTestAccount(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}

	// 凭据：内联优先（未保存的新行），否则按 source_id 取第一把
	plain := strings.TrimSpace(strOf(body, "credential"))
	sid := appInt(body, "source_id")
	if sid <= 0 {
		sid = appInt(body, "id")
	}
	var sk map[string]any
	if plain == "" {
		if sid <= 0 {
			apiErr(w, "缺少凭据：请提供 credential（凭据 JSON）或 source_id（已保存的源）", 400)
			return
		}
		// 已保存的源：取第一把启用凭据（与其它 relay 路由同口径）。
		// 注意这里不能用 relayCredentialWithKey：它内部会再次读 r.Body，
		// 而 body 已被本函数读过一次，再读只会拿到空。
		row, err := s.App.DB.QueryRow(
			"SELECT id, note, enabled, key_value FROM source_keys WHERE source_id = ? AND enabled = 1 ORDER BY id ASC LIMIT 1", sid)
		if err != nil || row == nil {
			apiErr(w, "该源没有可用的上游凭据", 400)
			return
		}
		plain = s.App.KeyDecrypt(strOf(row, "key_value"))
		if plain == "" {
			apiErr(w, "凭据解密失败（.keys/enc.key 不可用或数据损坏）", 400)
			return
		}
		sk = row
	}

	// 源记录：已保存则从库里取（拿 base_url / models / 协议），
	// 未保存则用前端传来的当前配置（弹窗里改了还没保存时最需要测）。
	src, msg := s.testRelaySource(body, sid)
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}

	// 协议：源记录优先，其次请求体（未保存的新行可能连源都没有）
	protocol := strings.ToLower(strings.TrimSpace(strOf(src, "protocol")))
	if protocol == "" {
		protocol = strings.ToLower(strings.TrimSpace(strOf(body, "protocol")))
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
	s.logSourceTest(src, sk, res)

	out := map[string]any{
		"ok":         res.OK,
		"model":      res.Model,
		"ms":         res.MS,
		"reply":      res.Reply,
		"reason":     res.Reason,
		"error_code": res.ErrCode,
		"http":       res.HTTPCode,
	}
	// 测试本身成功执行即返回 200，可用性由 ok 字段表达——
	// 否则前端拿到 4xx 还要从错误体里反解，容易把「账号不可用」误当成「接口出错」。
	apiOK(w, out)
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
