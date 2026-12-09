// 反代账号状态读写（对应 PHP common/relay-state.php）。
//
// 状态存 relay_account_state 表，按 (source_id, account_key) 唯一。
// HTTP 层的 relay_checkin_save / relay_credits_refresh 与后台调度
// 共用这套读写，避免两处 SQL 漂移。
package app

import (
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
	// checkin_failures：签到连续失败次数（2026-11-27）。
	// 决定下一次重试的退避步长——固定 30 分钟会错过上游早放开的窗口，
	// 详见 relayschedule.go 的 relayCheckinRetryDelay。
	"checkin_failures",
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
	// CheckinFailures 签到连续失败次数（2026-11-27）
	//
	// 决定下一次重试的指数退避步长；成功或「今天已签」时归零。
	CheckinFailures int
}

// RelayStateDefaults 默认值（与 PHP relay_state_defaults 一致）
//
// CheckinEnabled 默认 **1**（2026-11-26 改）：
// 反代账号的自动签到本来就是「默认开启」的产品语义（cron 首次发现时会写
// checkin_enabled=1），但状态行尚未建立时（刚新增账号、cron 还没跑到）
// 这里返回 0，前端账号块就显示「自动签到未勾选」——管理员以为要手动开，
// 于是逐个勾选保存。默认值与「首次发现」口径保持一致，消除这段错觉。
//
// 注意：这只是**未建行时的展示默认值**；已存在的状态行以库里的值为准，
// 管理员手动关掉的签到不会被这里改回来。
func RelayStateDefaults(accountKey string) RelayState {
	return RelayState{
		AccountKey:       accountKey,
		CheckinEnabled:   1,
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
	// 无数据库连接时按「无历史状态」处理：积分判定只在反代源触发，
	// 单元测试会用不带 DB 的 App，nil 解引用会直接 panic。
	if a.DB == nil {
		return RelayStateDefaults(accountKey)
	}
	row, err := a.DB.QueryRow(
		"SELECT * FROM relay_account_state WHERE source_id = ? AND account_key = ?",
		sourceID, accountKey)
	if err != nil || row == nil {
		return RelayStateDefaults(accountKey)
	}
	return relayStateFromRow(row, accountKey)
}

// relayStateFromRow 把一行 relay_account_state 映射成 RelayState（纯函数）。
//
// 抽出来供 RelayStateAll 复用：全表查询已经把整行读出来了，
// 不能再对每行发一条点查（缺陷 #8 的 N+1）。
func relayStateFromRow(row map[string]any, accountKey string) RelayState {
	st := RelayStateDefaults(accountKey)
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
	st.CheckinFailures = intOf(row, "checkin_failures")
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
		if out[sid] == nil {
			out[sid] = map[string]RelayState{}
		}
		// 直接用已读出的行构造，不再逐行点查（N+1 → 0 次额外查询）
		out[sid][key] = relayStateFromRow(row, key)
	}
	return out
}
