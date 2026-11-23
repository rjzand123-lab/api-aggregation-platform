// 反代渠道列表的数据投影（对齐 PHP api/admin-routes/relay-sources.php）。
//
// 职责：把 api_sources 里的反代源投影成前端「已配置的反代渠道」表能直接渲染的行：
// 协议展示名、账号标签、按账号聚合的积分/签到、模型行（vision + 倍率）、
// 合计剩余与「积分已用完」账号数。
//
// 为什么单独成文件：这段投影字段多（十几个），塞进 admincore.go 那种千行文件里
// 既难读也容易在下次改动时被漏改——前端读的是这一整组字段名，缺一个就是一个空列。
//
// 安全：凭据只在本文件内解密用于「派生账号标识 + 截断标签」，任何返回值都不含
// token / refreshToken / 完整 API Key（标签走 app.RelayAccountLabel 的截断口径）。
package httpsrv

import (
	"encoding/json"
	"strings"

	"aiapigo/internal/app"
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
			if !enabled {
				continue
			}
			enabledKeys++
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
				enabledByAccount[accKey] = true
				notesByAccount[accKey] = append(notesByAccount[accKey], map[string]any{
					"id": appInt(k, "id"), "note": strOf(k, "note"), "enabled": enabled,
				})
				if _, ok := creditsByAccount[accKey]; !ok {
					creditsByAccount[accKey] = credits
					checkinByAccount[accKey] = checkin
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
		"quota_status": quotaStatusText(s.App, row),
		"credits":      firstCredits,
		"checkin":      firstCheckin,
	}
}

// relayCreditsDoc 状态行 → 前端积分字段（口径与 PHP relay_state_credits 一致）
func relayCreditsDoc(st app.RelayState) map[string]any {
	return map[string]any{
		"remain":   floatPtrVal(st.CreditsRemain),
		"total":    floatPtrVal(st.CreditsTotal),
		"consumed": floatPtrVal(st.CreditsConsumed),
		"ratio":    floatPtrVal(st.CreditsRatio),
		"at":       int64PtrVal(st.CreditsAt),
		"error":    st.CreditsError,
		// 套餐明细：缓存里存的是 JSON 文本，解析失败时给空数组而不是 null，
		// 前端可直接 pkgs.length 判断有无明细
		"packages": parsePackages(st.CreditsPackages),
	}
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
//
// 做成 httpsrv 侧的本地包装而不是直接调 app.QuotaStatusOf：
// 一是把「取哪个字段、怎么格式化」这类展示逻辑留在展示层，
// 二是这个调用点历史上踩过一次编译期符号解析异常的坑，
// 用一层显式包装后语义不依赖编译器的跨包导出推断，更稳。
func quotaStatusText(a *app.App, row map[string]any) string {
	if a == nil || row == nil {
		return ""
	}
	return a.QuotaStatusOf(row)
}
