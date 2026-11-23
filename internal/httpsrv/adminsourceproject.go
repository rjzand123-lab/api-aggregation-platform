// 源列表行的「凭据 + 模型标签」投影（对应 PHP api/admin-routes/source-list.php 的尾段）。
//
// 职责：给 sources 路由的每一行补三样前端弹窗必需的数据：
//   - keys[]：解密后的凭据 + 账号标签，反代源还要带 account_key/credits
//     （弹窗「账号凭据」区据此显示「这是哪个号、还剩多少积分」）
//   - model_meta：模型标签（倍率/思考档位/能力），编辑时回填勾选状态
//   - is_relay / relay_name：后端单一来源判定，前端不再镜像协议表
//
// 安全：明文凭据只在本次响应里回到**管理员**的编辑弹窗（PHP 侧同样如此，
// 否则无法编辑既有密钥）；不写日志、不进其它列表接口。
package httpsrv

import (
	"strings"

	"aiapigo/internal/app"
)

// sourceModelMeta 某源模型标签的对外投影（字段名与 PHP model_meta_row 一致）
func (s *Server) sourceModelMeta(sid int) map[string]any {
	out := map[string]any{}
	meta := s.App.ModelMetaAll()[sid]
	for modelID, m := range meta {
		if m == nil {
			continue
		}
		var multiplier any
		if m.Multiplier != nil {
			multiplier = *m.Multiplier
		}
		out[modelID] = map[string]any{
			"speed_ms":          m.SpeedMs,
			"is_free":           m.IsFree,
			"vision":            m.Vision,
			"coding":            m.Coding,
			"chat":              m.Chat,
			"coding_ref":        m.CodingRef,
			"coding_ref_note":   m.CodingRefNote,
			"coding_ref_at":     nullableEmptyString(m.CodingRefAt),
			"coding_manual":     m.CodingManual,
			"multiplier":        multiplier,
			"effort_json":       m.EffortJSON,
			"thinking_mode":     m.ThinkingMode,
			"context_window":    m.ContextWindow,
			"max_output_tokens": m.MaxOutputTokens,
			// 三态能力字段（NULL=未知）。必须真的读出来下发：
			// 此前恒为 nil，前端编辑弹窗的「工具支持 / 上下文模式」永远显示
			// 「未知」，管理员改了保存后再打开还是未知 —— 看起来像设置没生效。
			"supports_tools":      intPtrAny(m.SupportsTools),
			"context_mode":        intPtrAny(m.ContextMode),
			"input_budget_tokens": intPtrAny(m.InputBudget),
		}
	}
	return out
}

// nullableEmptyString 空串 → null（前端把 null 与空串当作同一未配置态，但 PHP 回归 null）
func nullableEmptyString(v string) any {
	if strings.TrimSpace(v) == "" {
		return nil
	}
	return v
}

// sourceKeys 某源的凭据列表（解密 + 账号标签 + 积分缓存）
//
// relay 为 true 时才补 account/account_key/credits：普通源的密钥只是一串 Key，
// 没有「账号」概念，多算一次解密只是浪费。
func (s *Server) sourceKeys(sid int, protocol string, relay bool, states map[int]map[string]app.RelayState,
) []map[string]any {
	rows, err := s.App.DB.Query(
		`SELECT id, note, key_value, enabled, request_count, success_count, fail_count
		 FROM source_keys WHERE source_id = ? ORDER BY id ASC`, sid)
	if err != nil {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		plain := s.App.KeyDecrypt(strOf(row, "key_value"))
		item := map[string]any{
			"id":            intOfAny(row, "id"),
			"note":          strOf(row, "note"),
			"key_value":     plain,
			"enabled":       intOfAny(row, "enabled") == 1,
			"request_count": intOfAny(row, "request_count"),
			"success_count": intOfAny(row, "success_count"),
			"fail_count":    intOfAny(row, "fail_count"),
		}
		if relay {
			accountKey := app.RelayAccountKey(protocol, plain)
			item["account"] = app.RelayAccountLabel(protocol, plain)
			item["account_key"] = accountKey
			item["credits"] = relayCreditsDoc(states[sid][accountKey])
			// 签到状态一并下发：账号行要在「设备身份」按钮后显示「最近签到时间」
			// （今天 HH:MM / 昨天 HH:MM / MM-DD HH:MM）。缺这一项时前端只能显示空，
			// 管理员看不出这个账号今天到底签没签到。
			item["checkin"] = relayCheckinDoc(states[sid][accountKey])
		}
		out = append(out, item)
	}
	return out
}

// intPtrAny 指针 → any（nil 保持 null，供前端区分「未配置」与「配置为 0」）
func intPtrAny(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}
