// 反代账号定时任务：刷新积分缓存 + 到点自动签到（由 Scheduler 每分钟调用）。
// 参数与预算（RELAY_CREDITS_TTL/PER_RUN/CHECKIN_PER_RUN）与 PHP 侧一致；
// 账号维度只处理一次，签到排下一个自然日、失败 30 分钟后重试，详见提交说明。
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
	// KeyEnabled 该密钥行是否处于启用态。
	// 停用账号不参与转发，但签到照常：后台列表要能看到它，定时任务也要签。
	KeyEnabled bool
}

// relayAccountProtocols 支持「账号视图 + 积分 + 签到」的协议清单
//
// 单一来源：cron 的选源 SQL、签到/积分刷新、HTTP 层的账号校验与前端按钮显隐
// 都以它为准。加一个协议只改这里，避免「某处支持某处不支持」的漂移
// （此前 relaycron 的 SQL 写死 trae/workbuddy，qoder 即使实现了也永远轮不到）。
var relayAccountProtocols = []string{"trae", "workbuddy", "qoder", "doubao"}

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
	// ResourcePoints 不能用于对话的额度（如 WorkBuddy 资源点），单独下发。
	ResourcePoints float64
	// Packages 套餐/资源包明细（按套餐记账的渠道才有），形如
	// {name, capacity, remain, used, end_time}——只有一个总数时看不出套餐明细。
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
	case "doubao":
		// 豆包按 uid_tt 归属：同一账号重新扫码后 sessionid 会变，
		// 但 uid_tt 不变，用 cookie 内容指纹会让账号在重新登录后分裂。
		if cred := DoubaoParseCredential(plain); cred != nil {
			uid = strings.TrimSpace(doubaoCookiePairs(cred.Cookie)["uid_tt"])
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
	return a.relayAccountKeys(sourceID, protocol, false)
}

// RelayAccountKeysAll 某源下全部密钥（含停用）的账号视图。
// 签到用：停用只代表「不接转发流量」，签到是收益动作，停用账号照样签。
func (a *App) RelayAccountKeysAll(sourceID int, protocol string) []RelayAccountInfo {
	return a.relayAccountKeys(sourceID, protocol, true)
}

func (a *App) relayAccountKeys(sourceID int, protocol string, includeDisabled bool) []RelayAccountInfo {
	out := []RelayAccountInfo{}
	var keys []map[string]any
	if includeDisabled {
		keys = a.SourceKeysAll(sourceID)
	} else {
		keys = a.SourceKeysEnabled(sourceID)
	}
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
			KeyEnabled: intOf(k, "enabled") == 1,
		})
	}
	return out
}

// ---- 合并自 relaycron_part2.go ----

// 本文件由 relaycron.go 按职责拆分而来（原文件超 200 行硬上限）。

// RelayAccountCredits 查询账号积分（对齐 PHP relay_account_credits）
//
// keyID 是 source_keys.id：可续期渠道（qoder）需要在查询前先把过期 token 换掉
// 并把新 token 回写到该行，否则每次查询都在用旧 token 撞 401。
func (a *App) RelayAccountCredits(protocol, plain string, keyID int) RelayCreditsResult {
	switch protocol {
	case "trae":
		// 走 Resolve：过期凭据先续期再查（2026-12-11）。用 Parse 会让过期账号
		// 永远查不到积分——即使 refreshToken 完全可用。
		cred := a.TraeResolveCredential(plain, keyID)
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
		// 额度包明细一并透传：Trae 上游本来就给 user_entitlement_pack_list，
		// 只回合计数字时界面看不出这些额度是哪几个包给的、哪个先到期
		// （解析见 trae_probe_packs.go）。
		return RelayCreditsResult{
			OK: true, Remain: remain, Packages: r.Packages, Message: r.Message,
		}
	case "workbuddy":
		cred := WorkBuddyParseCredential(plain)
		if cred == nil {
			return RelayCreditsResult{Error: "WorkBuddy 凭据格式不对"}
		}
		r := a.WorkBuddyFetchCredits(plain, RelayAccountKey(protocol, plain))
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
			if v, ok := acc["capacity"].(float64); ok && v > 0 && strOf(acc, "unit") == "credits" {
				totalCap += v
			}
		}
		res := RelayCreditsResult{
			OK: true, Remain: r.Total, Message: r.Message, Packages: r.Accounts,
			ResourcePoints: r.ResourceTotal,
		}
		if totalCap > 0 {
			res.Total = &totalCap
		}
		return res
	case "qoder":
		// 额度是「主额度 + 加油包」的合并账，见 qoder_account.go
		return a.QoderFetchCredits(plain, keyID)
	case "doubao":
		// 豆包有两套账：额度（/alice/commerce，网页上看到的数字）与积分（/commerce/benefit_supply）。
		// 额度才是用户关心的余额，作为主显示；积分常为 0，只作为补充。
		cred := DoubaoParseCredential(plain)
		if cred == nil {
			return RelayCreditsResult{Error: "豆包凭据不可用，请先填写 Cookie"}
		}
		daKey := RelayAccountKey(protocol, plain)
		q := a.DoubaoFetchQuota(cred, daKey)
		if !q.OK {
			return q
		}
		if c := a.DoubaoFetchCredits(cred, daKey); c.OK && c.Remain > 0 {
			q.Message += "；积分 " + doubaoCreditText(c.Remain)
		}
		return q
	}
	return RelayCreditsResult{Error: "该渠道暂不支持积分查询"}
}

// RelayAccountCheckin 执行一次每日签到（对齐 PHP relay_account_checkin）
//
// keyID 同 RelayAccountCredits：qoder 在领取前可能需要先续期 token。
func (a *App) RelayAccountCheckin(protocol, plain string, keyID int) RelayCheckinResult {
	switch protocol {
	case "trae":
		// 同上：过期即续期，否则签到会在本地被直接判死（2026-12-11）。
		cred := a.TraeResolveCredential(plain, keyID)
		if cred == nil {
			return RelayCheckinResult{State: "failed", Message: "Trae 凭据格式不对"}
		}
		if msg := TraeCredentialError(cred); msg != "" {
			return RelayCheckinResult{State: "failed", Message: msg}
		}
		// 透传 account_key：签到换号后要把新号写回该账号的设备覆盖档
		// （实现「一个账号一个设备号」，下次直接用能用的号）
		r := a.TraeCheckin(cred, RelayAccountKey(protocol, plain))
		if !r.OK {
			return RelayCheckinResult{State: "failed", Message: r.Message}
		}
		// TraeCheckin 内部已做过 PHP 映射，这里直接透传；再映射一遍会让
		// 已签到的账号被判成「签到失败」（历史 bug）。
		return RelayCheckinResult{State: r.Status, Message: r.Message}
	case "workbuddy":
		cred := WorkBuddyParseCredential(plain)
		if cred == nil {
			return RelayCheckinResult{State: "failed", Message: "WorkBuddy 凭据格式不对"}
		}
		r := a.WorkBuddyCheckin(plain, RelayAccountKey(protocol, plain))
		if !r.OK {
			return RelayCheckinResult{State: "failed", Message: r.Message}
		}
		return RelayCheckinResult{State: r.Status, Message: r.Message}
	case "qoder":
		// 每日活动「领取」是真发送 POST claim，语义与 trae/workbuddy 同类
		return a.QoderClaimCampaign(plain, keyID)
	case "doubao":
		// 豆包每日签到领 200 额度（scene=pc_incentive_task_mvp_v3）
		cred := DoubaoParseCredential(plain)
		if cred == nil {
			return RelayCheckinResult{State: "failed", Message: "豆包凭据不可用，请先填写 Cookie"}
		}
		return a.DoubaoCheckin(cred, RelayAccountKey(protocol, plain))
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

// ---- 合并自 relaycron_part3.go ----

// 本文件由 relaycron.go 按职责拆分而来（原文件超 200 行硬上限）。

// relayCronSourceSQL cron 的选源 SQL
// 详细决策记录已移入知识库与提交说明。
func relayCronSourceSQL() string {
	return `SELECT id, protocol, status FROM api_sources
		 WHERE user_id IS NULL AND protocol IN (` + relayAccountProtocolSQL + `)
		 ORDER BY id ASC`
}

// relayCronSource 一个待调度的源（cron 选源的中间结构）
//
// 原来用匿名 struct 就地声明，抽成具名类型才能跨函数传递而不重复声明。
type relayCronSource struct {
	ID       int
	Protocol string
	Status   int
}

// relayCronLoadSources 查源并构造列表
//
// 错误原样上抛：调用方必须**立刻**返回空 summary，
// 不能继续往下走（下面还有贡献权益扫描等副作用，选源失败时不该执行）。
func (a *App) relayCronLoadSources() ([]relayCronSource, error) {
	rows, err := a.DB.Query(relayCronSourceSQL())
	if err != nil {
		return nil, err
	}
	var sources []relayCronSource
	for _, r := range rows {
		sources = append(sources, relayCronSource{
			ID: intOf(r, "id"), Protocol: strOf(r, "protocol"), Status: intOf(r, "status"),
		})
	}
	return sources, nil
}

// RelayCronRun 执行一次反代账号调度（对齐 PHP relay_cron_run）
// 详细决策记录已移入知识库与提交说明。
func (a *App) RelayCronRun() RelayCronSummary {
	sum := RelayCronSummary{}
	sources, err := a.relayCronLoadSources()
	if err != nil {
		return sum
	}

	now := a.Now()
	today := now.Format("2006-01-02")

	tasks := a.relayCronCollectTasks(&sum, sources, now, today)

	// 积分：按上次刷新时间排序，取前 2（最久未刷新的优先）
	sortCreditTasks(tasks.credits)
	a.relayCronRunCredits(&sum, tasks.credits)

	// 签到：按下次时间排序，取前 3（最先到的优先）
// 详细决策记录已移入知识库与提交说明。
	creditsLeft := RelayCreditsPerRun - minInt(len(tasks.credits), RelayCreditsPerRun)
	sortCheckinTasks(tasks.checkins)
	a.relayCronRunCheckins(&sum, tasks.checkins, now, creditsLeft)

	// 贡献权益失效扫描（2026-11-27）：
// 详细决策记录已移入知识库与提交说明。
	if n := a.SweepRevokedContribKeys(); n > 0 {
		log.Printf("贡献权益: 本轮解除 %d 个失效的贡献归属", n)
	}
	return sum
}

// SweepRevokedContribKeys 解除已失效上游的贡献归属，返回解除数量
// 详细决策记录已移入知识库与提交说明。
func (a *App) SweepRevokedContribKeys() int {
	rows, err := a.DB.Query(
		`SELECT o.id, o.source_key_id, k.enabled,
		        EXISTS(SELECT 1 FROM relay_account_state r
		                WHERE r.source_id = o.source_id
		                  AND r.credits_remain IS NOT NULL AND r.credits_remain <= 0) AS credits_exhausted
		 FROM source_key_owners o
		 LEFT JOIN source_keys k ON k.id = o.source_key_id
		 WHERE o.status = 1`)
	if err != nil {
		return 0
	}
	// 按解除原因分组：每组的 id 用一条 UPDATE ... WHERE id IN (...) 批量落库。
	byReason := map[string][]any{}
	for _, r := range rows {
		ownerID := intOf(r, "id")
		if ownerID <= 0 || intOf(r, "source_key_id") <= 0 {
			continue
		}
		reason := ""
		if _, ok := r["enabled"]; !ok || r["enabled"] == nil {
			reason = "上游密钥已删除"
		} else if intOf(r, "enabled") != 1 {
			reason = "上游密钥已停用"
		} else if intOf(r, "credits_exhausted") == 1 {
			reason = "上游账号积分已耗尽"
		}
		if reason == "" {
			continue
		}
		byReason[reason] = append(byReason[reason], ownerID)
	}
	n := 0
	for reason, ids := range byReason {
		sql := "UPDATE source_key_owners SET status = 0, revoked_at = NOW(), revoke_reason = ? " +
			"WHERE id IN (" + placeholders(len(ids)) + ") AND status = 1"
		affected, _, err := a.DB.Exec(sql, append([]any{reason}, ids...)...)
		if err == nil {
			n += int(affected)
		}
	}
	return n
}

// placeholders 生成 n 个逗号分隔的 ? 占位符（用于 IN (...) 参数化）。
func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	b := make([]byte, 0, n*2-1)
	for i := 0; i < n; i++ {
		if i > 0 {
			b = append(b, ',')
		}
		b = append(b, '?')
	}
	return string(b)
}

// ---- 合并自 relaycron_part4.go ----

// 本文件由 relaycron.go 按职责拆分而来（原文件超 200 行硬上限）。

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
