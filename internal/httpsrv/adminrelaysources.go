// 反代渠道列表的数据投影（对齐 PHP api/admin-routes/relay-sources.php）。
// 详细决策记录已移入知识库与提交说明。
package httpsrv

import (
	"aiapigo/internal/app"
	"encoding/json"
	"strings"
)

// relaySourceItem 组装一个反代源的列表行
//
// states 是全量状态缓存（一次查询，避免每源每账号各查一次库）。
func (s *Server) relaySourceItem(row map[string]any, states map[int]map[string]app.RelayState) map[string]any {
	sid := appInt(row, "id")
	protocol := strOf(row, "protocol")
	protoName := protocol
	for _, m := range relayProtocols {
		if m.ID == protocol {
			protoName = m.Name
			break
		}
	}

	// 该源全部密钥（含停用的：列表要能看出「这个账号停了」）
	keyRows := make([]map[string]any, 0, 4)
	account := "—"
	enabledKeys := 0
	creditsByAccount := map[string]map[string]any{}
	checkinByAccount := map[string]map[string]any{}
	labelByAccount := map[string]string{}
	enabledByAccount := map[string]bool{}
	notesByAccount := map[string][]map[string]any{}
	recoverByAccount := map[string]int{}
	order := make([]string, 0, 4)

	if rows, err := s.App.DB.Query(
		"SELECT id, note, key_value, enabled FROM source_keys WHERE source_id = ? ORDER BY id ASC", sid); err == nil {
		for _, k := range rows {
			plain := s.App.KeyDecrypt(strOf(k, "key_value"))
			label := app.RelayAccountLabel(protocol, plain)
			accKey := app.RelayAccountKey(protocol, plain)
			// 没有状态行时用默认值（checkin_start/end 是 00:00/23:59），
			// 不能用零值 RelayState{}：那会把时间窗渲染成空串，
			// 前端时间输入框显示空白，且与 PHP relay_state_defaults() 口径不一致。
			st, hasState := states[sid][accKey]
			if !hasState {
				st = app.RelayStateDefaults(accKey)
			}
			credits := relayCreditsDoc(st)
			checkin := relayCheckinDoc(st)
			enabled := appInt(k, "enabled") == 1

			keyRows = append(keyRows, map[string]any{
				"id":          appInt(k, "id"),
				"note":        strOf(k, "note"),
				"account":     label,
				"account_key": accKey,
				"enabled":     enabled,
				"credits":     credits,
				"checkin":     checkin,
			})
			if enabled {
				enabledKeys++
			}
			if account == "—" && label != "" && label != "—" {
				account = label
			}
			if accKey != "" {
				if _, seen := notesByAccount[accKey]; !seen {
					order = append(order, accKey)
					labelByAccount[accKey] = label
				} else if labelByAccount[accKey] == "—" || labelByAccount[accKey] == "" {
					labelByAccount[accKey] = label
				}
				// 停用账号也进签到列表（签到照常），仅「启用」标记取任意一把密钥
				// 是否启用：只要有一把启用就算启用，否则算停用。
				if enabled {
					enabledByAccount[accKey] = true
				}
				notesByAccount[accKey] = append(notesByAccount[accKey], map[string]any{
					"id": appInt(k, "id"), "note": strOf(k, "note"), "enabled": enabled,
				})
				if _, ok := creditsByAccount[accKey]; !ok {
					creditsByAccount[accKey] = credits
					checkinByAccount[accKey] = checkin
					// 积分用完的恢复倒计时（秒）：与徽标同一口径，见 relaycreditrecover.go。
					// 列表页账号块要显示「约 3小时20分后恢复」，否则管理员只知道
					// 「已用完」却不知道什么时候能再用。
					recoverByAccount[accKey] = s.App.RelayCreditRecover(row, st, s.App.Now())
				}
			}
		}
	}

	// 按账号聚合：列表页要的是「每个账号旁边各自的积分与签到」，
	// 不是每个 key 一行（同一账号常配主/备两把凭据）。
	accounts := make([]map[string]any, 0, len(order))
	remainSum := 0.0
	exhausted, unknown := 0, 0
	for _, accKey := range order {
		credits := creditsByAccount[accKey]
		accounts = append(accounts, map[string]any{
			"account_key": accKey,
			"account":     labelByAccount[accKey],
			"credits":     credits,
			"checkin":     checkinByAccount[accKey],
			"enabled":     enabledByAccount[accKey],
			"keys":        notesByAccount[accKey],
			// 恢复倒计时（0 = 不需要等）；前端按它显示「约 N 后恢复」
			"credit_seconds": recoverByAccount[accKey],
		})
		remain, ok := credits["remain"].(float64)
		if !ok {
			unknown++
			continue
		}
		remainSum += remain
		if remain <= 0 {
			exhausted++
		}
	}

	models := jsonStrings(strOf(row, "models"))
	meta := s.App.ModelMetaAll()[sid]
	modelRows := make([]map[string]any, 0, len(models))
	for _, m := range models {
		vision := false
		var multiplier any
		if mm := meta[m]; mm != nil {
			vision = mm.Vision == 1
			if mm.Multiplier != nil {
				multiplier = *mm.Multiplier
			}
		}
		modelRows = append(modelRows, map[string]any{
			"id": m, "vision": vision, "multiplier": multiplier,
		})
	}

	// 主账号（第一个启用密钥）的积分/签到，用于表格主行展示
	firstCredits := relayCreditsDoc(app.RelayStateDefaults(""))
	firstCheckin := relayCheckinDoc(app.RelayStateDefaults(""))
	if len(order) > 0 {
		firstCredits = creditsByAccount[order[0]]
		firstCheckin = checkinByAccount[order[0]]
	}

	return map[string]any{
		"id":                 sid,
		"user_id":            app.IntPtrOf(row, "user_id"),
		"owner_name":         strOf(row, "owner_name"),
		"name":               strOf(row, "name"),
		"protocol":           protocol,
		"protocol_name":      protoName,
		"account":            account,
		"keys":               keyRows,
		"accounts":           accounts,
		"credits_sum":        round2(remainSum),
		"accounts_exhausted": exhausted,
		"accounts_unknown":   unknown,
		"base_url":           strOf(row, "base_url"),
		"enabled":            appInt(row, "status") == 1,
		"key_count":          enabledKeys,
		"models":             models,
		"model_rows":         modelRows,
		"model_count":        len(models),
		"priority":           appInt(row, "priority"),
		"account_supported":  app.RelayAccountSupported(protocol),
		"quota_status":       quotaStatusText(s.App, row),
		"credits":            firstCredits,
		"checkin":            firstCheckin,
	}
}

// ---- 合并自 adminrelaysources_part2.go ----

// 本文件由 adminrelaysources.go 按职责拆分而来（原文件超 200 行硬上限）。

// relayCreditsDoc 状态行 → 前端积分字段（口径与 PHP relay_state_credits 一致）
func relayCreditsDoc(st app.RelayState) map[string]any {
	packages := parsePackages(st.CreditsPackages)
	creditPkgs, resourcePoints, creditRemain, creditTotal := splitCreditPackages(packages)
	remain := floatPtrVal(st.CreditsRemain)
	total := floatPtrVal(st.CreditsTotal)
	if resourcePoints > 0 {
		remain = creditRemain
		total = creditTotal
	}
	return map[string]any{
		"remain":          remain,
		"total":           total,
		"consumed":        floatPtrVal(st.CreditsConsumed),
		"ratio":           floatPtrVal(st.CreditsRatio),
		"at":              int64PtrVal(st.CreditsAt),
		"error":           st.CreditsError,
		"resource_points": resourcePoints,
		// 套餐明细：缓存里存的是 JSON 文本，解析失败时给空数组而不是 null，
		// 前端可直接 pkgs.length 判断有无明细
		"packages": creditPkgs,
	}
}

// splitCreditPackages 把可对话的 credits 套餐与资源点分开。
// 老缓存没有 unit 字段，按名称里的「资源点」兜底识别。
func splitCreditPackages(pkgs []map[string]any) (credits []map[string]any, resourcePoints, creditRemain, creditTotal float64) {
	credits = make([]map[string]any, 0, len(pkgs))
	for _, p := range pkgs {
		unit := strings.ToLower(strings.TrimSpace(strOf(p, "unit")))
		name := strOf(p, "name")
		isPoint := unit == "point" || (unit == "" && strings.Contains(name, "资源点"))
		if isPoint {
			resourcePoints += floatOfAny(p["remain"])
			continue
		}
		credits = append(credits, p)
		creditRemain += floatOfAny(p["remain"])
		creditTotal += floatOfAny(p["capacity"])
	}
	return credits, resourcePoints, creditRemain, creditTotal
}

// parsePackages 套餐明细 JSON → 数组；空/损坏一律返回空数组
func parsePackages(raw string) []map[string]any {
	out := []map[string]any{}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return []map[string]any{}
	}
	return out
}

// relayCheckinDoc 状态行 → 前端签到字段（口径与 PHP relay_source_checkin 一致）
//
// 2026-11-27 补上 failures：界面要能回答「重试了几次、还会不会再试」。
// 只给 state/message 时，管理员看到「上次签到失败」却不知道系统有没有
// 在继续尝试、下次什么时候试——于是只能反复手动点，或者以为功能坏了。
func relayCheckinDoc(st app.RelayState) map[string]any {
	// last_date 必须是 null 或字符串：前端拿它和「今天」逐字比对判「今日已签」
	var lastDate any
	if strings.TrimSpace(st.LastCheckinDate) != "" {
		lastDate = st.LastCheckinDate
	}
	return map[string]any{
		"enabled":   st.CheckinEnabled == 1,
		"start":     st.CheckinStart,
		"end":       st.CheckinEnd,
		"next_at":   int64PtrVal(st.NextCheckinAt),
		"last_at":   int64PtrVal(st.LastCheckinAt),
		"last_date": lastDate,
		"state":     st.LastCheckinState,
		"message":   st.LastCheckinMsg,
		// failures 连续失败次数：0=没失败过，>0 表示正在退避重试中
		"failures": st.CheckinFailures,
	}
}

// floatPtrVal 指针解引用，nil 保持 null（前端用 null 判「未知」）
func floatPtrVal(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

// int64PtrVal 指针解引用，nil 保持 null
func int64PtrVal(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}

// round2 保留两位小数（与 PHP round($v, 2) 对齐）
func round2(v float64) float64 {
	return float64(int64(v*100+0.5*signOf(v))) / 100
}

// signOf 取符号（round2 的舍入方向用）
func signOf(v float64) float64 {
	if v < 0 {
		return -1
	}
	return 1
}

// jsonStrings JSON 数组字符串 → []string（空/损坏返回空切片）
func jsonStrings(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return []string{}
	}
	var out []string
	if json.Unmarshal([]byte(raw), &out) != nil {
		return []string{}
	}
	clean := make([]string, 0, len(out))
	for _, m := range out {
		if strings.TrimSpace(m) != "" {
			clean = append(clean, m)
		}
	}
	return clean
}

// quotaStatusText 额度耗尽状态的可读文案（空串 = 正常）
func quotaStatusText(a *app.App, row map[string]any) string {
	if a == nil || row == nil {
		return ""
	}
	return a.QuotaStatusOf(row)
}
