// 本文件由 relaystate.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"encoding/json"
)

// RelayStateSaveCredits 缓存积分结果（失败时只写错误，不覆盖上次成功值）
func (a *App) RelayStateSaveCredits(sourceID int, accountKey string, credits map[string]any, errMsg string) error {
	fields := map[string]any{
		"credits_at":    a.Now().Unix(),
		"credits_error": truncateString(errMsg, 255),
	}
	// 只有拿到真实数值才写：nil 不能进 SQL（会被拼成 '<nil>'，
	// MySQL 报 Incorrect decimal value 1366，整条积分更新因此失败）。
	// 指针类型（*float64）要先解引用，驱动不会自动处理。
	if errMsg == "" {
		if f, ok := toFloatPtr(credits["remain"]); ok {
			fields["credits_remain"] = f
		}
		if f, ok := toFloatPtr(credits["total"]); ok {
			fields["credits_total"] = f
		}
		if f, ok := toFloatPtr(credits["consumed"]); ok {
			fields["credits_consumed"] = f
		}
		if f, ok := toFloatPtr(credits["ratio"]); ok {
			fields["credits_ratio"] = f
		}
		// 套餐明细：有就存 JSON，没有则不动旧值（换协议/上游临时不返回明细时，
		// 不该把上次查到的套餐清空——那会让界面突然「查不到套餐」）
		if pkgs, ok := credits["packages"]; ok && pkgs != nil {
			if b, err := json.Marshal(pkgs); err == nil {
				fields["credits_packages"] = truncateString(string(b), 8000)
			}
		}
	}
	return a.RelayStateUpsert(sourceID, accountKey, fields)
}

// RelayStateSaveCheckin 记录一次签到结果，并写入下一次时间
func (a *App) RelayStateSaveCheckin(sourceID int, accountKey string, state, msg string, next *int64) error {
	// 已了结状态：claimed/already/unsupported/disabled
	lastDate := a.Now().Format("2006-01-02")
	fields := map[string]any{
		"last_checkin_state": truncateString(state, 16),
		"last_checkin_msg":   truncateString(msg, 255),
		"last_checkin_at":    a.Now().Unix(),
		"last_checkin_date":  lastDate,
	}
	// next 是 *int64：必须解引用后传值，直接塞指针会被 driver 拼成 '<nil>'，
	// MySQL 报 Data truncated 1265，整条签到结果写不进去。
	if next != nil {
		fields["next_checkin_at"] = *next
	} else {
		fields["next_checkin_at"] = nil
	}
	return a.RelayStateUpsert(sourceID, accountKey, fields)
}

func truncateString(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// sourceProtocol 按源 id 取协议名（用于补齐 relay_account_state.protocol 必填列）
func (a *App) sourceProtocol(sourceID int) (string, error) {
	row, err := a.DB.QueryRow("SELECT protocol FROM api_sources WHERE id = ?", sourceID)
	if err != nil || row == nil {
		return "", err
	}
	return strOf(row, "protocol"), nil
}

// toFloatPtr 把 any 解成 float64；指针/ nil 都能正确处理
//
// 存在的意义：积分结果里 remain 是 float64，total/consumed/ratio 是 *float64，
// 混在 map 里直接写库会让 NULL 变成 '<nil>' 字符串导致 SQL 报错。
func toFloatPtr(v any) (float64, bool) {
	switch x := v.(type) {
	case nil:
		return 0, false
	case float64:
		return x, true
	case *float64:
		if x == nil {
			return 0, false
		}
		return *x, true
	}
	return 0, false
}
