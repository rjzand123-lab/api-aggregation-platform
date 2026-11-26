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
