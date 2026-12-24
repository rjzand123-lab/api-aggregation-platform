// 管理端源保存路由：写源主表、高级字段（tier/思考/上下文预算/额度识别）、
// 模型能力元数据，并异步触发字段能力探测。
//
// 从 adminsources.go 拆出（原单函数超 50 行、文件超 200 行硬上限）。
package httpsrv

import (
	"encoding/json"
	"log"
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// adminSourcesSave 保存源（含高级字段与模型能力元数据）
func (s *Server) adminSourcesSave(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	var userID int
	if uid := appInt(body, "user_id"); uid > 0 {
		userID = uid
	}
	// 字段映射、默认值与钳负见 sourceinput.go 的 parseSourceInput（用户端共用同一份）：
	// 这里不再逐字段抄一遍，抄一次就多一处会分叉的默认值（Priority 就是这么分的）。
	in, msg := normalizeAdminSourceInput(parseSourceInput(body, userID, sourceInputOpts{Admin: true}))
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	in.Keys, msg = s.resolveMaskedSourceKeys(in.ID, in.Keys)
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	res := s.App.SaveUserSource(in)
	if res.Err != "" {
		apiErr(w, res.Err, 400)
		return
	}
	// 管理端可设置 tier、thinking_mode 等高级字段
	if res.ID > 0 {
		if v, ok := body["tier"]; ok {
			// 档位夹紧到 0..3；旧调用方传 4 映射成 3 最高（不降成免费源），其它越界夹 0。
			t := intOfAny(map[string]any{"v": v}, "v")
			if t == app.TierRelay {
				t = app.TierMax
			} else if t < 0 || t > app.TierMax {
				t = 0
			}
			s.App.DB.Exec("UPDATE api_sources SET tier = ? WHERE id = ?", t, res.ID)
		}
		if v, ok := body["thinking_mode"]; ok {
			// 思考形态白名单只有 0/1/2（自动/注入/不注入），越界夹成 0，与 tier 同口径。
			tm := intOfAny(map[string]any{"v": v}, "v")
			if tm < app.ThinkingModeAuto || tm > app.ThinkingModeOff {
				tm = app.ThinkingModeAuto
			}
			s.App.DB.Exec("UPDATE api_sources SET thinking_mode = ? WHERE id = ?", tm, res.ID)
		}
		// 源级上下文模式（2026-12-09）：-1 / null = 跟随系统设置 → 库里存 NULL。
		// 三态必须能表达：NULL（跟随）、0（透明）、1（平衡）、2（保护）。
		// 缺字段时不动（部分保存不应把已设的值抹成 NULL）。
		if v, ok := body["context_mode"]; ok {
			cm := -1
			if v != nil {
				cm = intOfAny(map[string]any{"v": v}, "v")
			}
			if cm >= 0 && cm <= 2 {
				s.App.DB.Exec("UPDATE api_sources SET context_mode = ? WHERE id = ?", cm, res.ID)
			} else {
				s.App.DB.Exec("UPDATE api_sources SET context_mode = NULL WHERE id = ?", res.ID)
			}
		}
		if v, ok := body["context_budget_chars"]; ok {
			// 上下文预算（字符数）夹到 0~2000000（2026-12-09 审计修复 #4）：
			// 负数会让上下文预算判定出现「必然超限」或「永不裁剪」的极端分支
			// （消费方 internal/app/trae_part4.go:35、trimctx.go），
			// 上限 200 万字符已远超任何真实模型窗口，再大只会被静默截断。
			cb := intOfAny(map[string]any{"v": v}, "v")
			if cb < 0 {
				cb = 0
			}
			if cb > 2000000 {
				cb = 2000000
			}
			s.App.DB.Exec("UPDATE api_sources SET context_budget_chars = ? WHERE id = ?", cb, res.ID)
		}
		// 额度耗尽识别与刷新时刻（第2条）：
		// 空串表示「用内置默认」，必须原样写入空串而不是跳过——
		// 跳过会让管理员「清空该字段」这个动作永远不生效（旧值残留）。
		if v, ok := body["quota_exhausted_codes"]; ok {
			s.App.DB.Exec("UPDATE api_sources SET quota_exhausted_codes = ? WHERE id = ?", strOf(map[string]any{"v": v}, "v"), res.ID)
		}
		if v, ok := body["quota_reset_keywords"]; ok {
			s.App.DB.Exec("UPDATE api_sources SET quota_reset_keywords = ? WHERE id = ?", strOf(map[string]any{"v": v}, "v"), res.ID)
		}
		if v, ok := body["session_affinity"]; ok {
			s.App.DB.Exec("UPDATE api_sources SET session_affinity = ? WHERE id = ?",
				clampTriState(intOfAny(map[string]any{"v": v}, "v")), res.ID)
		}
		if v, ok := body["key_exclusive"]; ok {
			s.App.DB.Exec("UPDATE api_sources SET key_exclusive = ? WHERE id = ?",
				clampTriState(intOfAny(map[string]any{"v": v}, "v")), res.ID)
		}
		if v, ok := body["quota_reset_hour"]; ok {
			h := intOfAny(map[string]any{"v": v}, "v")
			if h < 0 || h > 23 {
				h = 0
			}
			s.App.DB.Exec("UPDATE api_sources SET quota_reset_hour = ? WHERE id = ?", h, res.ID)
		}
		// 额度包显示开关（2026-11-26）：渠道级查看偏好。
		//
		// 只在 body 带该键时才写：普通 API 源弹窗没有这两个控件，
		// 若无条件写 0 会把它们从默认的「开」改成「关」。
		// 值一律夹成 0/1（tinyint 不接受其它数字）。
		if v, ok := body["credits_pkg_show"]; ok {
			s.App.DB.Exec("UPDATE api_sources SET credits_pkg_show = ? WHERE id = ?",
				app.BoolToIntVal(v), res.ID)
		}
		if v, ok := body["credits_pkg_hide_used"]; ok {
			s.App.DB.Exec("UPDATE api_sources SET credits_pkg_hide_used = ? WHERE id = ?",
				app.BoolToIntVal(v), res.ID)
		}
		s.App.CacheClear("sources")
		// 反代渠道保存后立即为所有账号建签到状态行，抹掉定时调度建行的时序差；
		// 协议以库里刚写好的值为准，RelayInitAccountStates 内部还会再校验反代协议。
		proto := ""
		if row, e := s.App.DB.QueryRow("SELECT protocol FROM api_sources WHERE id = ?", res.ID); e == nil && row != nil {
			proto = strOf(row, "protocol")
		}
		if n := s.App.RelayInitAccountStates(res.ID, proto); n > 0 {
			log.Printf("relay: 保存渠道 %d 后初始化 %d 个账号的签到状态", res.ID, n)
		}
	}
	// 新源/改过的源异步探测字段能力（思考形态等），不阻塞保存响应；
	// model_meta 须在 res.ID 确定后写入，否则管理员填的上下文窗口等存完即丢。
	if res.ID > 0 {
		if mm, ok := body["model_meta"].(map[string]any); ok && len(mm) > 0 {
			s.App.ModelMetaSaveMap(res.ID, mm)
		}
	}
	// 探测有成本（数条真实请求），所以放 goroutine 里做。
	if res.ID > 0 {
		s.App.ScheduleProbeNewSource(res.ID)
		// 输入预算探测：新源的模型还没历史请求，反推不出结论，只能主动探。
		// 已有历史数据的老源不会走到这里（保存时不重复探），由调度器兜底。
		s.App.ScheduleInputBudgetProbe(res.ID)
	}
	apiSourceSaved(w, res)

}

// normalizeAdminSourceInput 管理端保存前的基础校验与归一（限额套 app.NormalizeAccountLimits）；
// 返回中文错误文案或空串。容器层校验只拦截明显非法值，业务约束仍由 app 层最终把关。
func normalizeAdminSourceInput(in app.SaveSourceInput) (app.SaveSourceInput, string) {
	if in.ProviderIDSet && in.ProviderID < 0 {
		return in, "供应商 ID 不能为负数"
	}
	if in.WeightSet && in.Weight < 0 {
		return in, "权重不能为负数"
	}
	if in.ConnectTimeoutMsSet && in.ConnectTimeoutMs < 0 {
		return in, "连接超时不能为负数"
	}
	if in.MaxConnsSet && in.MaxConns < 0 {
		return in, "最大并发连接不能为负数"
	}
	if in.ModelMapCapabilitySet && in.ModelMapCapability != "" {
		var m map[string]any
		if json.Unmarshal([]byte(in.ModelMapCapability), &m) != nil {
			return in, "model_map_capability 必须是 JSON 对象（{源内模型: 能力归属模型}）"
		}
	}
	for i := range in.Keys {
		k := in.Keys[i]
		if k.WeightSet && k.Weight < 0 {
			return in, "账号权重不能为负数"
		}
		lim, msg := app.NormalizeAccountLimits(app.AccountLimits{
			Weight: k.Weight, MaxConcurrency: k.MaxConcurrency,
			RPMLimit: k.RPMLimit, TPMLimit: k.TPMLimit, ExpiresAt: k.ExpiresAt,
		})
		if msg != "" {
			return in, msg
		}
		in.Keys[i].MaxConcurrency = lim.MaxConcurrency
		in.Keys[i].RPMLimit = lim.RPMLimit
		in.Keys[i].TPMLimit = lim.TPMLimit
		in.Keys[i].ExpiresAt = lim.ExpiresAt
	}
	return in, ""
}

// isMaskedKeyValue 判断密钥值是否为脱敏掩码（app.ContribKeyMask 的输出含 ****）。
func isMaskedKeyValue(v string) bool {
	v = strings.TrimSpace(v)
	return v == "(空)" || strings.Contains(v, "****")
}

// resolveMaskedSourceKeys 把编辑弹窗回传的脱敏掩码还原为库中原文（仅当掩码匹配现有密钥）；
// 避免把掩码写回库覆盖真实密钥；无法匹配时返回错误。明文只在服务端内存中使用，不回传。
func (s *Server) resolveMaskedSourceKeys(sourceID int, keys []app.SourceKeyInput) ([]app.SourceKeyInput, string) {
	out := make([]app.SourceKeyInput, len(keys))
	copy(out, keys)
	hasMasked := false
	for _, k := range out {
		if isMaskedKeyValue(k.Value) {
			hasMasked = true
			break
		}
	}
	if !hasMasked {
		return out, ""
	}
	if sourceID <= 0 {
		return keys, "密钥值不能是脱敏掩码，请填写完整密钥"
	}
	if s.App == nil || s.App.DB == nil {
		return keys, "数据库不可用"
	}
	existing, errMsg := s.App.SourceKeySecrets(sourceID)
	if errMsg != "" {
		return keys, errMsg
	}
	for i := range out {
		val := strings.TrimSpace(out[i].Value)
		if !isMaskedKeyValue(val) {
			continue
		}
		hit := -1
		if out[i].ID > 0 {
			for j := range existing {
				if existing[j].ID == out[i].ID && existing[j].Mask == val {
					hit = j
					break
				}
			}
		} else {
			note := strings.TrimSpace(out[i].Note)
			for j := range existing {
				if existing[j].Mask != val {
					continue
				}
				if hit < 0 || (note != "" && existing[j].Note == note) {
					hit = j
				}
				if note != "" && existing[j].Note == note {
					break
				}
			}
		}
		if hit < 0 {
			return keys, "密钥值看起来是脱敏掩码，且未匹配到现有密钥，请重新填写完整密钥"
		}
		out[i].Value = existing[hit].Plain
		if out[i].ID == 0 {
			out[i].ID = existing[hit].ID
		}
	}
	return out, ""
}
