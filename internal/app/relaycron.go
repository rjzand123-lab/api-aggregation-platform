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
