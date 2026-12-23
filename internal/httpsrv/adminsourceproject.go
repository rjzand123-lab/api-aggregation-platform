// 源列表行投影：keys[]（管理员弹窗解密用，不写日志）、model_meta、is_relay/relay_name。
package httpsrv

import (
	"encoding/json"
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
		row := map[string]any{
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
		if m.ProvidersJSON != "" {
			var providers []string
			if json.Unmarshal([]byte(m.ProvidersJSON), &providers) == nil && len(providers) > 0 {
				row["providers"] = providers
			}
		}
		out[modelID] = row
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

// sourceKeys 某源的凭据列表（解密 + 账号标签 + 积分缓存）；反代源才补账号与积分。
func (s *Server) sourceKeys(sid int, protocol string, relay bool, src map[string]any,
	states map[int]map[string]app.RelayState,
) []map[string]any {
	rows, err := s.App.DB.Query(
		`SELECT id, note, key_value, enabled, request_count, success_count, fail_count, shared
		 FROM source_keys WHERE source_id = ? ORDER BY id ASC`, sid)
	if err != nil {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		plain := s.App.KeyDecrypt(strOf(row, "key_value"))
		keyID := intOfAny(row, "id")
		item := map[string]any{
			"id":            keyID,
			"note":          strOf(row, "note"),
			"key_value":     plain,
			"enabled":       intOfAny(row, "enabled") == 1,
			"request_count": intOfAny(row, "request_count"),
			"success_count": intOfAny(row, "success_count"),
			"fail_count":    intOfAny(row, "fail_count"),
			// 连续失败次数：达到 SourceKeyMaxFail(3) 即被自动降级跳过。
			// 前端据此显示「已降级」徽标——否则管理员只看到账号「启用」，
			// 却不知道它实际已不参与转发。
			"consecutive_fail": intOfAny(row, "consecutive_fail"),
			// 共享号标记（2026-12-11）：勾了就优先消耗。缺列时 intOfAny 得 0，
			// 前端表现为「全部未勾选」——所以 schemacheck 把它列成了必需列。
			"shared": intOfAny(row, "shared") == 1,
		}
		// 实时可用性状态只在 Redis（TTL 键），读取时现场查：冷却中/额度耗尽/占用中/已降级。
		item["cooldown_seconds"] = s.App.KeyCooldownRemaining(keyID)
		item["quota_seconds"] = s.App.QuotaCooldownRemaining(keyID)
		item["busy"] = s.App.KeyLeaseActive(keyID)
		if relay {
			accountKey := app.RelayAccountKey(protocol, plain)
			// 积分耗尽的恢复倒计时：**必须在算 health 之前算好**，
			// 否则徽标会在「积分已用完」的账号上显示「可用」——
			// 因为积分耗尽不会在 Redis 留下冷却键（见 relaycreditrecover.go）。
			item["credit_seconds"] = s.App.RelayCreditRecover(src, states[sid][accountKey], s.App.Now())
			item["account"] = app.RelayAccountLabel(protocol, plain)
			item["account_key"] = accountKey
			item["credits"] = relayCreditsDoc(states[sid][accountKey])
			// 签到状态一并下发：账号行要在「设备身份」按钮后显示「最近签到时间」
			// （今天 HH:MM / 昨天 HH:MM / MM-DD HH:MM）。缺这一项时前端只能显示空，
			// 管理员看不出这个账号今天到底签没签到。
			item["checkin"] = relayCheckinDoc(states[sid][accountKey])
		}
		// health 是给前端直接用的结论（后端算好，避免前后端判定口径漂移）。
		// 放在 relay 分支之后：反代账号要先补上 credit_seconds 才能正确判定。
		item["health"] = keyHealthOf(item)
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

// keyHealthOf 把密钥实时状态归一成 {level,label,seconds}，由后端算避免前后端判定顺序漂移。
func keyHealthOf(item map[string]any) map[string]any {
	enabled, _ := item["enabled"].(bool)
	if !enabled {
		return map[string]any{"level": "off", "label": "已停用", "seconds": 0}
	}
	if cf, ok := item["consecutive_fail"].(int); ok && cf >= 3 {
		return map[string]any{"level": "degraded", "label": "已降级", "seconds": 0}
	}
	sec := func(k string) int {
		if v, ok := item[k].(int); ok {
			return v
		}
		return 0
	}
	// 额度耗尽优先：它代表「今天都用不了」，比限流严重
	if q := sec("quota_seconds"); q > 0 {
		return map[string]any{"level": "quota", "label": "额度耗尽", "seconds": q}
	}
	// 积分用完（反代账号）：与「额度耗尽」同属「等到某个时刻才恢复」，
	// 但来源不同——额度耗尽来自上游 402/关键词判定，积分用完来自
	// 后台刷到的积分余额。两者都不在 Redis 冷却键里，所以必须单独判定，
	// 否则就是本次的 bug：余额 0 的账号一路显示「可用」。
	if c := sec("credit_seconds"); c > 0 {
		return map[string]any{"level": "ncredit", "label": "积分已用完", "seconds": c}
	}
	if c := sec("cooldown_seconds"); c > 0 {
		return map[string]any{"level": "cooling", "label": "限流冷却", "seconds": c}
	}
	if b, _ := item["busy"].(bool); b {
		return map[string]any{"level": "busy", "label": "占用中", "seconds": 0}
	}
	return map[string]any{"level": "ok", "label": "可用", "seconds": 0}
}
