// 行级「单密钥测试」路由实现（source_key_test），从 admin-source-test.go 拆出。
// 职责：拼源记录→真跑一次对话→落测试日志→组装可读结果；是唯一允许
// 「未保存配置」参与测试的接口，便于审计。
// 入参：source_id + key（已保存源）或 source + key（未保存配置）；
// key 与 source 只在内存流转，不落库、不写日志正文。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
	"aiapigo/internal/observability"
)

// adminSourceKeyTest 用指定密钥真实测一次对话
func (s *Server) adminSourceKeyTest(w http.ResponseWriter, r *http.Request, body map[string]any, sid int) {
	key := strings.TrimSpace(strOf(body, "key"))
	// 列表接口对密钥脱敏后，回传的可能是掩码（含 ****）或只带 key_id；
	// 此时按 key_id 从库取原文，避免把掩码当密钥发给上游导致「测试失败」。
	if sid > 0 && (key == "" || isMaskedKeyValue(key)) && appInt(body, "key_id") > 0 {
		if secrets, msg := s.App.SourceKeySecrets(sid); msg == "" {
			kid := appInt(body, "key_id")
			for _, sec := range secrets {
				if sec.ID == kid {
					key = sec.Plain
					break
				}
			}
		}
		if key == "" {
			apiErr(w, "该密钥行不存在或已失效，请刷新后重试", 400)
			return
		}
		if isMaskedKeyValue(key) {
			apiErr(w, "该行密钥无法还原，请重新填写完整密钥后再测试", 400)
			return
		}
	}
	if key == "" {
		apiErr(w, "该行还没有填写上游密钥", 400)
		return
	}
	model := strings.TrimSpace(strOf(body, "model"))

	src, sk, msg := s.testSourceRecord(body, sid)
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}

	res := s.App.TestSourceKey(src, sk, key, model)
	s.logSourceTest(src, sk, res, observability.RequestIDFrom(r.Context()))

	out := map[string]any{
		"ok":       res.OK,
		"model":    res.Model,
		"ms":       res.MS,
		"reply":    res.Reply,
		"reason":   res.Reason,
		"http":     res.HTTPCode,
		"raw_body": res.RawBody,
		// token 用量一并回传：管理员能看到这次测试真实消耗了多少（不扣钱）
		"prompt_tokens":     res.Usage.Prompt,
		"completion_tokens": res.Usage.Completion,
	}
	// 测试执行成功即 200，可用性由 ok 字段表达——
	// 否则前端拿到 4xx 还要从错误体里反解，容易把「账号不可用」误当成「接口出错」。
	apiOK(w, out)
}

// testSourceRecord 取得要测试的源记录与密钥行。
// 返回 errMsg 非空表示无法测试（缺配置/源不存在）。
// 支持内存态源：编辑弹窗未保存的新配置也能先测，避免把错误配置写进库。
func (s *Server) testSourceRecord(body map[string]any, sid int) (map[string]any, map[string]any, string) {
	// 优先：前端传来的当前配置（未保存场景）
	if raw, ok := body["source"].(map[string]any); ok && raw != nil {
		src := map[string]any{}
		for _, k := range []string{
			"id", "name", "base_url", "protocol", "models", "vision_models",
			"model_map", "model_aliases", "extra_headers", "use_proxy",
			"rate_limit_codes", "context_budget_chars", "thinking_mode",
			"quota_exhausted_codes", "quota_reset_keywords", "quota_reset_hour",
			"tier", "status", "priority",
		} {
			if v, ok := raw[k]; ok {
				src[k] = v
			}
		}
		if strings.TrimSpace(strOf(src, "base_url")) == "" {
			return nil, nil, "该源还没有填写请求地址（base_url）"
		}
		// SSRF 白名单（2026-12-09 审计修复 #9）：未保存的源同样是「用户可控的
		// base_url」，只判空就直接发真实 HTTP 请求会绕过保存路径的 UrlGuardError，
		// 管理员可用它探测内网。口径与保存路径 internal/app/sourcemanage_normalize.go:92
		// 完全一致——同一地址在「保存」被拒，在「测试」也必须被拒。
		if msg := app.UrlGuardError(strOf(src, "base_url"), "源地址"); msg != "" {
			return nil, nil, msg
		}
		// 内存态源的 id 可能为 0：TestSourceKey 只用它取费率与日志归属，
		// 0 表示「无费率」，不影响请求本身。
		return src, nil, ""
	}

	// 常规：已保存的源
	if sid <= 0 {
		return nil, nil, "缺少源信息：请提供 source_id 或 source（当前弹窗配置）"
	}
	src, err := s.App.DB.QueryRow("SELECT * FROM api_sources WHERE id = ?", sid)
	if err != nil || src == nil {
		return nil, nil, "源不存在"
	}
	// 密钥行：前端传了 key_id 就按行取（日志要记到具体那一把），否则留空
	kid := appInt(body, "key_id")
	if kid > 0 {
		if row, err := s.App.DB.QueryRow(
			"SELECT id, note, enabled FROM source_keys WHERE id = ? AND source_id = ?", kid, sid); err == nil {
			return src, row, ""
		}
	}
	return src, nil, ""
}

// firstEnabledKey 取该源第一把启用密钥（渠道级测试用）
//
// 与 probeKey 同口径，但不解密失败时返回空串由调用方给出明确文案。
func (s *Server) firstEnabledKey(sid int) (string, map[string]any) {
	keys := s.App.SourceKeysEnabled(sid)
	if len(keys) == 0 {
		return "", nil
	}
	return s.App.KeyDecrypt(strOf(keys[0], "key_value")), keys[0]
}

// logSourceTest 写一条测试日志（is_admin_test=1，不属于任何客户端密钥）
//
// 刻意不调 BillingCharge：测试不该从任何用户钱包扣款。token 用量仍入库，
// 便于管理员看到「这次测试真实烧了多少」。
func (s *Server) logSourceTest(src, sk map[string]any, res app.SourceTestResult, requestID string) {
	p := app.LogParams{
		RequestID:      requestID,
		Source:         src,
		SourceKey:      sk,
		Model:          res.Model,
		Success:        res.OK,
		HTTP:           res.HTTPCode,
		UpstreamStatus: res.HTTPCode,
		MS:             int(res.MS),
		Error:          res.Reason,
		Tokens:         res.Usage,
		IsAdminTest:    true,
		ErrorSource:    app.ErrSourceUpstream,
	}
	if !res.OK && res.HTTPCode == 0 {
		// 连不上/超时：没有上游状态码，按网络错误归类
		p.ErrorSource = app.ErrSourceNetwork
	}
	s.App.LogRequest(p)
}
