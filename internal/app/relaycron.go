// 反代账号定时任务（对应 PHP common/relay-cron.php relay_cron_run）。
//
// 职责：刷新积分缓存 + 到点自动签到。由 Scheduler 每分钟调用。
//
// 参数与 PHP 完全一致：
//
//	RELAY_CREDITS_TTL     = 1800（积分缓存 30 分钟）
//	RELAY_CREDITS_PER_RUN = 2（每轮最多刷新 2 个账号，避免吃光上游预算）
//	RELAY_CHECKIN_PER_RUN = 3（每轮最多执行 3 次签到）
//
// 关键设计（来自 PHP 注释，都是踩过坑的）：
//   - 同一账号可能配多把密钥（主/备），**账号维度只处理一次**，
//     否则同一行状态被重复刷新、还把单轮预算吃光导致别的账号轮不到。
//   - 首次发现账号（状态行为空）默认开启全天随机签到，与"一般就是全天
//     随机某个时间签到"的预期一致；不需要可在列表里关掉。
//   - 签到已了结 → 排到下一个自然日窗口；失败 → 今天窗口内 30 分钟后重试，
//     避免失败后每 30 分钟无限重试。
package app

import (
	"crypto/sha256"
	"encoding/hex"
	"log"
	"strings"
)

const (
	// RelayCreditsTTLDefault 积分缓存时长默认值（秒）= 5 分钟
	//
	// 可被 settings 的 relay_credits_interval 覆盖（后台「积分刷新间隔」）。
	// 默认 5 分钟：反代额度变化不频繁，但用户盯着数字时需要相对及时。
	RelayCreditsTTLDefault = 300
	// RelayCreditsIntervalKey settings 里保存积分刷新间隔的键（单位秒）
	RelayCreditsIntervalKey = "relay_credits_interval"
	// RelayCreditsPerRun 每轮最多刷新的账号数
	RelayCreditsPerRun = 2
	// RelayCheckinPerRun 每轮最多执行的签到次数
	RelayCheckinPerRun = 3
)

// RelayCreditsTTLSeconds 当前生效的积分刷新间隔（秒）
//
// 读 settings，非法/未设置时回落到默认 5 分钟。下限 60 秒、上限 24 小时，
// 防止配置成 0（每轮都刷，把上游打爆）或离谱的大值。
func (a *App) RelayCreditsTTLSeconds() int {
	raw := a.SettingGet(RelayCreditsIntervalKey, "")
	if raw == "" {
		return RelayCreditsTTLDefault
	}
	n := AtoiSafe(raw)
	if n < 60 {
		n = 60
	}
	if n > 86400 {
		n = 86400
	}
	return n
}

// RelayAccountInfo 一个反代账号（含明文凭据）
type RelayAccountInfo struct {
	SourceID   int
	Protocol   string
	AccountKey string
	KeyID      int
	Plain      string
}

// relayAccountProtocols 支持「账号视图 + 积分 + 签到」的协议清单
//
// 单一来源：cron 的选源 SQL、签到/积分刷新、HTTP 层的账号校验与前端按钮显隐
// 都以它为准。加一个协议只改这里，避免「某处支持某处不支持」的漂移
// （此前 relaycron 的 SQL 写死 trae/workbuddy，qoder 即使实现了也永远轮不到）。
var relayAccountProtocols = []string{"trae", "workbuddy", "qoder"}

// relayAccountProtocolSQL 供 SQL IN (...) 使用的协议清单字面量
//
// 只由上面的常量表拼出（不含任何外部输入），因此可安全内联进 SQL；
// 唯一用途是让 SQL 与 Go 侧清单保持同一份来源。
var relayAccountProtocolSQL = func() string {
	parts := make([]string, len(relayAccountProtocols))
	for i, p := range relayAccountProtocols {
		parts[i] = "'" + p + "'"
	}
	return strings.Join(parts, ", ")
}()

// RelayAccountSupported 该协议是否有账号视图（积分/签到）
func RelayAccountSupported(protocol string) bool {
	for _, p := range relayAccountProtocols {
		if p == protocol {
			return true
		}
	}
	return false
}

// RelayCronSummary 一次调度的统计
type RelayCronSummary struct {
	Accounts      int
	Credits       int
	CreditsFailed int
	Checkin       int
	CheckinFailed int
}

// RelayCreditsResult 积分查询结果（对齐 PHP relay_account_credits 的返回）
type RelayCreditsResult struct {
	OK       bool
	Remain   float64
	Total    *float64
	Consumed *float64
	Ratio    *float64
	// Packages 套餐/资源包明细（WorkBuddy 等按套餐记账的渠道才有）。
	//
	// 为什么必须有：这些渠道的「余额」是多个套餐各自的剩余额合计，只回一个
	// 总数时管理员看不出「还剩多少、哪个套餐先到期」。早期这里不往下传，
	// 于是编辑弹窗的「查积分」只显示一个数字，看起来像没查到套餐。
	// 每条形如 {name, capacity, remain, used, end_time}。
	Packages []map[string]any
	Error    string
	Message  string
}

// RelayCheckinResult 签到结果（对齐 PHP relay_account_checkin 的返回）
type RelayCheckinResult struct {
	State   string
	Message string
}

// RelayAccountKey 从明文凭据派生稳定账号标识（对齐 PHP relay_account_key）
//
// 优先用凭据里的账号 uid（Trae: userId / WorkBuddy: uid）；
// 没有 uid（如裸 API Key）时退化为内容指纹，保证「同一把钥匙仍是同一账号」。
func RelayAccountKey(protocol, plain string) string {
	plain = strings.TrimSpace(plain)
	if plain == "" {
		return ""
	}
	uid := ""
	switch protocol {
	case "trae":
		if cred := TraeParseCredential(plain); cred != nil {
			uid = strings.TrimSpace(strOf(cred, "userId"))
		}
	case "workbuddy":
		if cred := WorkBuddyParseCredential(plain); cred != nil {
			uid = strings.TrimSpace(cred.UID)
		}
	case "qoder":
		// qoder 的状态行必须按 uid 归属：PAT 交换会重签 token，
		// 用内容指纹当标识会让「同一次登录」在续期后变成另一个账号，
		// 积分与签到历史平白断裂。
		if cred := QoderParseCredential(plain); cred != nil {
			uid = strings.TrimSpace(cred.UID)
		}
	}
	if uid != "" {
		if len([]rune(uid)) > 64 {
			uid = string([]rune(uid)[:64])
		}
		return uid
	}
	sum := sha256.Sum256([]byte(protocol + "\x00" + plain))
	return "k:" + hex.EncodeToString(sum[:])[:24]
}

// relayAccountKeys 某源下所有启用密钥的账号视图（对齐 PHP relay_account_keys）
func (a *App) RelayAccountKeys(sourceID int, protocol string) []RelayAccountInfo {
	out := []RelayAccountInfo{}
	keys := a.SourceKeysEnabled(sourceID)
	for _, k := range keys {
		plain := a.KeyDecrypt(strOf(k, "key_value"))
		if plain == "" {
			continue
		}
		key := RelayAccountKey(protocol, plain)
		if key == "" {
			continue
		}
		out = append(out, RelayAccountInfo{
			SourceID:   sourceID,
			Protocol:   protocol,
			AccountKey: key,
			KeyID:      intOf(k, "id"),
			Plain:      plain,
		})
	}
	return out
}

// RelayAccountCredits 查询账号积分（对齐 PHP relay_account_credits）
//
// keyID 是 source_keys.id：可续期渠道（qoder）需要在查询前先把过期 token 换掉
// 并把新 token 回写到该行，否则每次查询都在用旧 token 撞 401。
func (a *App) RelayAccountCredits(protocol, plain string, keyID int) RelayCreditsResult {
	switch protocol {
	case "trae":
		cred := TraeParseCredential(plain)
		if cred == nil {
			return RelayCreditsResult{Error: "Trae 凭据格式不对，请重新上传 storage.json"}
		}
		if msg := TraeCredentialError(cred); msg != "" {
			return RelayCreditsResult{Error: msg}
		}
		r := a.TraeFetchCredits(cred)
		if !r.OK {
			return RelayCreditsResult{Error: r.Error}
		}
		var remain float64
		if r.Remain != nil {
			remain = *r.Remain
		}
		return RelayCreditsResult{
			OK: true, Remain: remain, Message: r.Message,
		}
	case "workbuddy":
		cred := WorkBuddyParseCredential(plain)
		if cred == nil {
			return RelayCreditsResult{Error: "WorkBuddy 凭据格式不对"}
		}
		r := a.WorkBuddyFetchCredits(plain)
		if !r.OK {
			return RelayCreditsResult{Error: r.Error}
		}
		// WorkBuddy 的余额是「各套餐本周期剩余额之和」，套餐之间互不共享，
		// 所以总额 = 各套餐 CycleCapacitySize 之和（逐个 clamp 后再加，见
		// WorkBuddyFetchCredits 的注释）。把明细一并带出去：
		// 只回一个合计数字时，弹窗里「查积分」看不到是哪个套餐、各自还剩多少、
		// 什么时候到期——这正是「查积分不显示套餐」的成因。
		totalCap := 0.0
		for _, acc := range r.Accounts {
			if v, ok := acc["capacity"].(float64); ok && v > 0 {
				totalCap += v
			}
		}
		res := RelayCreditsResult{
			OK: true, Remain: r.Total, Message: r.Message, Packages: r.Accounts,
		}
		if totalCap > 0 {
			res.Total = &totalCap
		}
		return res
	case "qoder":
		// 额度是「主额度 + 加油包」的合并账，见 qoder_account.go
		return a.QoderFetchCredits(plain, keyID)
	}
	return RelayCreditsResult{Error: "该渠道暂不支持积分查询"}
}

// RelayAccountCheckin 执行一次每日签到（对齐 PHP relay_account_checkin）
//
// keyID 同 RelayAccountCredits：qoder 在领取前可能需要先续期 token。
func (a *App) RelayAccountCheckin(protocol, plain string, keyID int) RelayCheckinResult {
	switch protocol {
	case "trae":
		cred := TraeParseCredential(plain)
		if cred == nil {
			return RelayCheckinResult{State: "failed", Message: "Trae 凭据格式不对"}
		}
		if msg := TraeCredentialError(cred); msg != "" {
			return RelayCheckinResult{State: "failed", Message: msg}
		}
		r := a.TraeCheckin(cred)
		if !r.OK {
			return RelayCheckinResult{State: "failed", Message: r.Message}
		}
		// PHP 映射：claimed→claimed, already-claimed→already, disabled→unsupported, failed→failed
		state := r.Status
		switch state {
		case "claimed":
			state = "claimed"
		case "already-claimed":
			state = "already"
		case "disabled":
			state = "unsupported"
		default:
			state = "failed"
		}
		return RelayCheckinResult{State: state, Message: r.Message}
	case "workbuddy":
		cred := WorkBuddyParseCredential(plain)
		if cred == nil {
			return RelayCheckinResult{State: "failed", Message: "WorkBuddy 凭据格式不对"}
		}
		r := a.WorkBuddyCheckin(plain)
		if !r.OK {
			return RelayCheckinResult{State: "failed", Message: r.Message}
		}
		return RelayCheckinResult{State: r.Status, Message: r.Message}
	case "qoder":
		// 每日活动「领取」是真发送 POST claim，语义与 trae/workbuddy 同类
		return a.QoderClaimCampaign(plain, keyID)
	}
	return RelayCheckinResult{State: "unsupported", Message: "该渠道暂不支持签到"}
}

// creditTask 一个积分刷新任务
type creditTask struct {
	sid                  int
	at                   int64
	keyID                int
	protocol, key, plain string
}

// checkinTask 一个签到任务
type checkinTask struct {
	sid                              int
	next                             int64
	keyID                            int
	protocol, key, plain, start, end string
}

// RelayCronRun 执行一次反代账号调度（对齐 PHP relay_cron_run）
func (a *App) RelayCronRun() RelayCronSummary {
	sum := RelayCronSummary{}
	rows, err := a.DB.Query(
		`SELECT id, protocol FROM api_sources
		 WHERE user_id IS NULL AND status = 1 AND protocol IN (` + relayAccountProtocolSQL + `)
		 ORDER BY id ASC`)
	if err != nil {
		return sum
	}
	var sources []struct {
		ID       int
		Protocol string
	}
	for _, r := range rows {
		sources = append(sources, struct {
			ID       int
			Protocol string
		}{
			ID: intOf(r, "id"), Protocol: strOf(r, "protocol"),
		})
	}

	now := a.Now()
	today := now.Format("2006-01-02")

	// 账号维度去重：同一账号配了多把密钥只处理一次
	seen := map[string]bool{}

	var creditTasks []creditTask
	var checkinTasks []checkinTask

	// 积分刷新间隔（秒）：本轮统一取值，避免循环内反复读 settings
	creditsTTL := a.RelayCreditsTTLSeconds()

	for _, src := range sources {
		for _, acc := range a.RelayAccountKeys(src.ID, src.Protocol) {
			once := itoa(acc.SourceID) + "|" + acc.AccountKey
			if seen[once] {
				continue
			}
			seen[once] = true
			sum.Accounts++

			st := a.RelayStateGet(acc.SourceID, acc.AccountKey)

			// 首次发现该账号：默认开启全天随机签到
			if st.Protocol == "" {
				next := RelayScheduleNext(now.Unix(), "00:00", "23:59", a.Loc())
				_ = a.RelayStateUpsert(acc.SourceID, acc.AccountKey, map[string]any{
					"protocol":        src.Protocol,
					"checkin_enabled": 1,
					"checkin_start":   "00:00",
					"checkin_end":     "23:59",
					"next_checkin_at": next,
				})
				st = a.RelayStateGet(acc.SourceID, acc.AccountKey)
			} else if st.Protocol != src.Protocol {
				_ = a.RelayStateUpsert(acc.SourceID, acc.AccountKey, map[string]any{
					"protocol": src.Protocol,
				})
			}

			// 积分刷新任务
			at := int64(0)
			if st.CreditsAt != nil {
				at = *st.CreditsAt
			}
			if at <= 0 || now.Unix()-at >= int64(creditsTTL) {
				creditTasks = append(creditTasks, creditTask{
					sid: acc.SourceID, at: at, keyID: acc.KeyID,
					protocol: acc.Protocol, key: acc.AccountKey, plain: acc.Plain,
				})
			}

			// 到点签到任务
			if st.CheckinEnabled == 1 && st.NextCheckinAt != nil &&
				*st.NextCheckinAt > 0 && *st.NextCheckinAt <= now.Unix() &&
				st.LastCheckinDate != today {
				checkinTasks = append(checkinTasks, checkinTask{
					sid: acc.SourceID, next: *st.NextCheckinAt, keyID: acc.KeyID,
					protocol: acc.Protocol, key: acc.AccountKey, plain: acc.Plain,
					start: st.CheckinStart, end: st.CheckinEnd,
				})
			}
		}
	}

	// 积分：按上次刷新时间排序，取前 2（最久未刷新的优先）
	sortCreditTasks(creditTasks)
	for i := 0; i < len(creditTasks) && i < RelayCreditsPerRun; i++ {
		t := creditTasks[i]
		r := a.RelayAccountCredits(t.protocol, t.plain, t.keyID)
		if r.OK {
			// 只带非 nil 的字段：Total/Consumed/Ratio 是指针，某些渠道（Trae）
			// 只返回 remain。把 nil 指针塞进 map 会被拼成字面量 '<nil>'，
			// MySQL 报 error 1366 Incorrect decimal value 整条 UPDATE 失败。
			cv := map[string]any{"remain": r.Remain}
			if r.Total != nil {
				cv["total"] = *r.Total
			}
			if r.Consumed != nil {
				cv["consumed"] = *r.Consumed
			}
			if r.Ratio != nil {
				cv["ratio"] = *r.Ratio
			}
			// 套餐明细一并缓存：后台列表与弹窗都读这份缓存，缺了它
			// 就只能显示合计数字（WorkBuddy 明明有多个套餐）
			if len(r.Packages) > 0 {
				cv["packages"] = r.Packages
			}
			// 不再丢弃写库错误：失败要计入 Failed，否则日志报「成功」而库里没变
			if e := a.RelayStateSaveCredits(t.sid, t.key, cv, ""); e != nil {
				log.Printf("积分保存失败 sid=%d: %v", t.sid, e)
				sum.CreditsFailed++
				continue
			}
			sum.Credits++
		} else {
			_ = a.RelayStateSaveCredits(t.sid, t.key, nil, r.Error)
			sum.CreditsFailed++
		}
	}

	// 签到：按下次时间排序，取前 3（最先到的优先）
	sortCheckinTasks(checkinTasks)
	for i := 0; i < len(checkinTasks) && i < RelayCheckinPerRun; i++ {
		t := checkinTasks[i]
		r := a.RelayAccountCheckin(t.protocol, t.plain, t.keyID)

		// 已了结 → 下一个自然日窗口内随机；失败 → 今天窗口内 30 分钟后重试
		settled := r.State == "claimed" || r.State == "already" ||
			r.State == "unsupported" || r.State == "disabled"
		var next int64
		if settled {
			next = RelayScheduleNext(now.Unix()+86400, t.start, t.end, a.Loc())
		} else {
			next = RelayScheduleRetry(now.Unix(), t.start, t.end, a.Loc())
		}
		_ = a.RelayStateSaveCheckin(t.sid, t.key, r.State, r.Message, &next)

		if r.State == "claimed" || r.State == "already" {
			sum.Checkin++
			// 签到可能刚发放积分：立刻刷新，让账号旁边的数字当场恢复
			cr := a.RelayAccountCredits(t.protocol, t.plain, t.keyID)
			if cr.OK {
				cv := map[string]any{
					"remain":   cr.Remain,
					"total":    cr.Total,
					"consumed": cr.Consumed,
					"ratio":    cr.Ratio,
				}
				if len(cr.Packages) > 0 {
					cv["packages"] = cr.Packages
				}
				_ = a.RelayStateSaveCredits(t.sid, t.key, cv, "")
			}
		} else {
			sum.CheckinFailed++
		}
	}
	return sum
}

// sortCreditTasks 按 at 升序（最久未刷新的优先）
func sortCreditTasks(tasks []creditTask) {
	for i := 1; i < len(tasks); i++ {
		for j := i; j > 0 && tasks[j].at < tasks[j-1].at; j-- {
			tasks[j], tasks[j-1] = tasks[j-1], tasks[j]
		}
	}
}

// sortCheckinTasks 按 next 升序（最先到的优先）
func sortCheckinTasks(tasks []checkinTask) {
	for i := 1; i < len(tasks); i++ {
		for j := i; j > 0 && tasks[j].next < tasks[j-1].next; j-- {
			tasks[j], tasks[j-1] = tasks[j-1], tasks[j]
		}
	}
}
