// 反代账号状态读写（对应 PHP common/relay-state.php）。
//
// 状态存 relay_account_state 表，按 (source_id, account_key) 唯一。
// HTTP 层的 relay_checkin_save / relay_credits_refresh 与后台调度
// 共用这套读写，避免两处 SQL 漂移。
package app

import (
	"encoding/json"
	"strings"
)

// RelayStateColumns 允许写入的列（白名单，杜绝外部键名拼进 SQL）
var RelayStateColumns = []string{
	"protocol", "checkin_enabled", "checkin_start", "checkin_end",
	"next_checkin_at", "last_checkin_date", "last_checkin_at",
	"last_checkin_state", "last_checkin_msg",
	"credits_remain", "credits_total", "credits_consumed", "credits_ratio",
	"credits_at", "credits_error",
	// credits_packages：套餐/资源包明细 JSON（WorkBuddy 等按套餐记账的渠道）。
	// 只存 credits_remain 一个合计时，弹窗重开后就看不出「哪个套餐还剩多少、
	// 何时到期」；实测 WorkBuddy 明明有 5 个套餐，界面却只有一个数字。
	"credits_packages",
	// 设备身份：device_seed 非空时，machine/session 由它派生（后台可一键换一组）；
	// 三个都为空 = 沿用按本机盐派生（默认行为，与升级前一致）
	"device_seed", "device_machine", "device_session",
}

// RelayState 一个账号的反代状态
type RelayState struct {
	AccountKey       string
	Protocol         string
	CheckinEnabled   int
	CheckinStart     string
	CheckinEnd       string
	NextCheckinAt    *int64
	LastCheckinDate  string
	LastCheckinAt    *int64
	LastCheckinState string
	LastCheckinMsg   string
	CreditsRemain    *float64
	CreditsTotal     *float64
	CreditsConsumed  *float64
	CreditsRatio     *float64
	CreditsAt        *int64
	CreditsError     string
	// CreditsPackages 套餐明细 JSON 原文（解析失败/未缓存时为空串）
	CreditsPackages string
}

// RelayStateDefaults 默认值（与 PHP relay_state_defaults 一致）
func RelayStateDefaults(accountKey string) RelayState {
	return RelayState{
		AccountKey:       accountKey,
		CheckinStart:     "00:00",
		CheckinEnd:       "23:59",
		LastCheckinState: "",
		LastCheckinMsg:   "",
		CreditsError:     "",
	}
}

// RelayStateUpsert 写入状态（UPSERT）
//
// protocol 是必填列（NOT NULL 且无默认值），但调用方（签到/积分刷新）只关心
// 状态字段，不会每次带上协议。早期没人补这一列，导致**新账号首次写入必然失败**
// （签到结果与积分静默丢失，库里只剩旧行）。这里统一按 source_id 反查补齐。
func (a *App) RelayStateUpsert(sourceID int, accountKey string, fields map[string]any) error {
	if sourceID <= 0 || accountKey == "" || len(fields) == 0 {
		return nil
	}
	if _, ok := fields["protocol"]; !ok {
		if p, err := a.sourceProtocol(sourceID); err == nil && p != "" {
			fields["protocol"] = p
		}
	}
	cols := make([]string, 0, len(fields))
	vals := make([]any, 0, len(fields))
	for _, c := range RelayStateColumns {
		if v, ok := fields[c]; ok {
			cols = append(cols, c)
			vals = append(vals, v)
		}
	}
	if len(cols) == 0 {
		return nil
	}
	place := make([]string, len(cols))
	for i := range place {
		place[i] = "?"
	}
	updates := make([]string, len(cols))
	for i, c := range cols {
		updates[i] = "`" + c + "` = VALUES(`" + c + "`)"
	}
	sql := "INSERT INTO relay_account_state (source_id, account_key, " +
		strings.Join(cols, ", ") + ") VALUES (?, ?, " + strings.Join(place, ", ") +
		") ON DUPLICATE KEY UPDATE " + strings.Join(updates, ", ")
	_, _, err := a.DB.Exec(sql, append([]any{sourceID, accountKey}, vals...)...)
	return err
}

// RelayStateGet 取单个账号状态；不存在返回默认值
func (a *App) RelayStateGet(sourceID int, accountKey string) RelayState {
	st := RelayStateDefaults(accountKey)
	row, err := a.DB.QueryRow(
		"SELECT * FROM relay_account_state WHERE source_id = ? AND account_key = ?",
		sourceID, accountKey)
	if err != nil || row == nil {
		return st
	}
	st.AccountKey = strOf(row, "account_key")
	st.Protocol = strOf(row, "protocol")
	st.CheckinEnabled = intOf(row, "checkin_enabled")
	st.CheckinStart = strOf(row, "checkin_start")
	st.CheckinEnd = strOf(row, "checkin_end")
	st.LastCheckinDate = strOf(row, "last_checkin_date")
	st.LastCheckinState = strOf(row, "last_checkin_state")
	st.LastCheckinMsg = strOf(row, "last_checkin_msg")
	st.CreditsError = strOf(row, "credits_error")
	st.CreditsPackages = strOf(row, "credits_packages")
	if v, ok := row["next_checkin_at"]; ok && v != nil {
		t := int64(intOf(row, "next_checkin_at"))
		st.NextCheckinAt = &t
	}
	if v, ok := row["last_checkin_at"]; ok && v != nil {
		t := int64(intOf(row, "last_checkin_at"))
		st.LastCheckinAt = &t
	}
	if v, ok := row["credits_at"]; ok && v != nil {
		t := int64(intOf(row, "credits_at"))
		st.CreditsAt = &t
	}
	if v, ok := row["credits_remain"]; ok && v != nil {
		f := floatOf(row, "credits_remain")
		st.CreditsRemain = &f
	}
	if v, ok := row["credits_total"]; ok && v != nil {
		f := floatOf(row, "credits_total")
		st.CreditsTotal = &f
	}
	if v, ok := row["credits_consumed"]; ok && v != nil {
		f := floatOf(row, "credits_consumed")
		st.CreditsConsumed = &f
	}
	if v, ok := row["credits_ratio"]; ok && v != nil {
		f := floatOf(row, "credits_ratio")
		st.CreditsRatio = &f
	}
	return st
}

// RelayStateAll 全部状态：[source_id][account_key] => 状态行
func (a *App) RelayStateAll() map[int]map[string]RelayState {
	out := map[int]map[string]RelayState{}
	rows, err := a.DB.Query("SELECT * FROM relay_account_state")
	if err != nil {
		return out
	}
	for _, row := range rows {
		sid := intOf(row, "source_id")
		key := strOf(row, "account_key")
		st := a.RelayStateGet(sid, key)
		if out[sid] == nil {
			out[sid] = map[string]RelayState{}
		}
		out[sid][key] = st
	}
	return out
}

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
