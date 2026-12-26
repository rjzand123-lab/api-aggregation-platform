// 阶段 7 T7.9：API Key 泄露检测规则（纯函数，可单测）。
//
// 泄露的特征不是「Key 还在用」，而是同一把 Key 同时从多个来源被使用：
// 多 IP、多 UA 并发、短时高频新 IP。正常用户换网（WiFi→4G）会换 IP，
// 但不会在同一分钟里冒出十几个不同 IP 同时在打。所以阈值按「去重计数 +

// 时间窗」判定，不按单次 IP 变化判定（否则手机切网就误报）。

// 本文件只做「事实 → 是否命中」，不写库、不碰 App：命中后的风险事件由
// app.RiskEvent 落 risk_events（见 app/riskevent.go 的 SubmitRiskEvent）。
// 默认只告警不自动禁用（§4.3）：是否 disable_key 由 app 层 settings 开关决定。
package risk

import (
	"net/netip"
	"strings"
	"time"
)

// 泄露规则码（命中结果里的 rule 字段，写进 detail 便于人工判断）
const (
	LeakRuleMultiIP     = "multi_ip"     // 窗口内多 IP 使用同一 Key
	LeakRuleMultiUA     = "multi_ua"     // 窗口内多 UA 并发
	LeakRuleBurstNewIP  = "burst_new_ip" // 短时内出现大量从未见过的新 IP
	LeakRuleIPAndUABoth = "ip_ua_both"   // IP 与 UA 同时多来源（最强信号）
)

// KeyLeakConfig 泄露检测阈值（可配置）。
//
// 字段语义：nil 指针 = 用默认值；非 nil 即「显式设定」（包括设为 0，
// 用于关闭某条规则）。为什么用指针而不是「0 = 用默认」：阈值 0 有真实
// 含义（关闭该规则），若 0 被当默认值，管理员就没法关掉误报多的规则。

type KeyLeakConfig struct {
	Window           *time.Duration // 统计窗口，默认 5 分钟
	DistinctIPs      *int           // 窗口内不同 IP 数达到即命中，默认 3；0=关闭该规则
	DistinctUAs      *int           // 窗口内不同 UA 数达到即命中，默认 4；0=关闭该规则
	BurstNewIPs      *int           // 短时新 IP 数达到即命中，默认 6；0=关闭该规则
	BurstNewIPWin    *time.Duration // 新 IP 突增的短窗，默认 60 秒
	KnownIPRetention *time.Duration // 「历史见过」IP 的保留期，默认 24 小时
}

// KeyLeakDefaultConfig 默认阈值：宁可漏报也不误伤正常用户（可在线调）。
func KeyLeakDefaultConfig() KeyLeakConfig {
	return KeyLeakConfig{
		Window:           durPtr(5 * time.Minute),
		DistinctIPs:      intPtr(3),
		DistinctUAs:      intPtr(4),
		BurstNewIPs:      intPtr(6),
		BurstNewIPWin:    durPtr(time.Minute),
		KnownIPRetention: durPtr(24 * time.Hour),
	}
}

// Normalize 把 nil 字段填默认值；负值回退默认（配置来自 settings 文本，
// 脏值不能把阈值变成负数——负数会让每次请求都命中，等于全网误报）。
// 显式 0 保留（= 关闭该规则），这是「可配置」的一部分。
func (c KeyLeakConfig) Normalize() KeyLeakConfig {
	d := KeyLeakDefaultConfig()
	if c.Window == nil {
		c.Window = d.Window
	} else if *c.Window < 0 {
		c.Window = d.Window
	}
	if c.DistinctIPs == nil {
		c.DistinctIPs = d.DistinctIPs
	} else if *c.DistinctIPs < 0 {
		c.DistinctIPs = d.DistinctIPs
	}
	if c.DistinctUAs == nil {
		c.DistinctUAs = d.DistinctUAs
	} else if *c.DistinctUAs < 0 {
		c.DistinctUAs = d.DistinctUAs
	}
	if c.BurstNewIPs == nil {
		c.BurstNewIPs = d.BurstNewIPs
	} else if *c.BurstNewIPs < 0 {
		c.BurstNewIPs = d.BurstNewIPs
	}
	if c.BurstNewIPWin == nil {
		c.BurstNewIPWin = d.BurstNewIPWin
	} else if *c.BurstNewIPWin < 0 {
		c.BurstNewIPWin = d.BurstNewIPWin
	}
	if c.KnownIPRetention == nil {
		c.KnownIPRetention = d.KnownIPRetention
	} else if *c.KnownIPRetention < 0 {
		c.KnownIPRetention = d.KnownIPRetention
	}
	return c
}

// 指针构造小工具：让「不设置 = 默认」与「设为 0 = 关闭规则」在调用侧可区分。
func intPtr(v int) *int                     { return &v }
func durPtr(v time.Duration) *time.Duration { return &v }

// KeyUse 一次 Key 使用事实（来自请求日志/鉴权：IP、UA、时间）。
// 只放判定所需的最小字段——不放 Key 明文，避免规则层持有/打印密钥。
type KeyUse struct {
	IP string
	UA string
	At time.Time
}

// KeyLeakHit 命中结果（未命中返回 nil）。
type KeyLeakHit struct {
	Rule     string // 命中的规则码（LeakRule*）
	Severity int    // 1=info 2=warn 3=high，与 app.RiskSeverity* 同口径
	Reason   string // 人读原因（写 detail，勿含 Key 明文）
	IPs      int    // 参与判定的不同 IP 数
	UAs      int    // 参与判定的不同 UA 数
	NewIPs   int    // 短时新 IP 数
	OldIPs   int    // 之前见过的 IP 数
}

// EvaluateKeyLeak 判定一批使用事实是否命中泄露规则。
//
// 入参：
//   - known: 该 Key 在窗口之前见过、且仍在保留期内的历史 IP（用于区分
//     「新 IP」与「老 IP」；换网一次只算一个新 IP，不会触发突增）；

//   - facts: 本次待判定的使用事实（可含窗口外的旧事实，函数内部按窗口过滤）；
//   - cfg: 阈值（nil 字段用默认值；显式 0 关闭对应规则）。

// 判定策略：同时评估所有规则，取「严重度最高」的一条返回；严重度相同
// 时按优先级 ip_ua_both > multi_ip > burst_new_ip > multi_ua。

// 为什么不是「先命中先返回」：默认阈值下 6 个新 IP 会同时满足 multi_ip
// 与 burst_new_ip（新 IP 必然也是不同 IP），先判 burst 会把 high 事件
// 降级成 warn；取最高严重度才符合「泄露越像真的，报得越重」。
// 只返回一条是刻意的：同一次判定写多条事件只会刷屏，管理员要的是
// 「这把 Key 有问题」，而不是五个重复事件。

func EvaluateKeyLeak(facts []KeyUse, known map[string]time.Time, cfg KeyLeakConfig) *KeyLeakHit {
	c := cfg.Normalize()
	if len(facts) == 0 {
		return nil
	}
	now := newestFactAt(facts)
	inWindow := factsInWindow(facts, now, *c.Window)
	if len(inWindow) == 0 {
		return nil
	}
	ips, uas := distinctSources(inWindow)
	hit := &KeyLeakHit{IPs: len(ips), UAs: len(uas), NewIPs: 0, OldIPs: 0}
	// 新 IP 计数与「多 IP」共用同一次统计：调用方只判一次。
	hit.NewIPs, hit.OldIPs = countNewIPs(inWindow, known, *c.KnownIPRetention, *c.BurstNewIPWin, now)
	var cands []*KeyLeakHit
	// 短时新 IP 突增（warn）：新 IP 集中在短窗内——「换 IP 刷」的典型形态
	if *c.BurstNewIPs > 0 && hit.NewIPs >= *c.BurstNewIPs {
		cands = append(cands, &KeyLeakHit{Rule: LeakRuleBurstNewIP, Severity: 2,
			Reason: "短时内同一 Key 出现大量新 IP", IPs: hit.IPs, UAs: hit.UAs,
			NewIPs: hit.NewIPs, OldIPs: hit.OldIPs})
	}
	// IP 与 UA 同时多来源（high）：泄露信号最强（同一批请求被多个来源并发打）
	if *c.DistinctIPs > 0 && *c.DistinctUAs > 0 && hit.IPs >= *c.DistinctIPs && hit.UAs >= *c.DistinctUAs {
		cands = append(cands, &KeyLeakHit{Rule: LeakRuleIPAndUABoth, Severity: 3,
			Reason: "窗口内同一 Key 同时出现多 IP 与多 UA", IPs: hit.IPs, UAs: hit.UAs,
			NewIPs: hit.NewIPs, OldIPs: hit.OldIPs})
	}
	// 多 IP（high）
	if *c.DistinctIPs > 0 && hit.IPs >= *c.DistinctIPs {
		cands = append(cands, &KeyLeakHit{Rule: LeakRuleMultiIP, Severity: 3,
			Reason: "窗口内同一 Key 从多个 IP 使用", IPs: hit.IPs, UAs: hit.UAs,
			NewIPs: hit.NewIPs, OldIPs: hit.OldIPs})
	}
	// 多 UA 并发（warn）
	if *c.DistinctUAs > 0 && hit.UAs >= *c.DistinctUAs {
		cands = append(cands, &KeyLeakHit{Rule: LeakRuleMultiUA, Severity: 2,
			Reason: "窗口内同一 Key 出现多个 UA 并发", IPs: hit.IPs, UAs: hit.UAs,
			NewIPs: hit.NewIPs, OldIPs: hit.OldIPs})
	}
	return pickSeverest(cands)
}

// leakPriority 同严重度时的规则优先级（越小越优先，越「像泄露」）
func leakPriority(rule string) int {
	switch rule {
	case LeakRuleIPAndUABoth:
		return 0
	case LeakRuleMultiIP:
		return 1
	case LeakRuleBurstNewIP:
		return 2
	default:
		return 3
	}
}

// pickSeverest 取严重度最高的候选；同严重度按 leakPriority 取最像泄露的。
// 空候选返回 nil（未命中）。
func pickSeverest(cands []*KeyLeakHit) *KeyLeakHit {
	if len(cands) == 0 {
		return nil
	}
	best := cands[0]
	for _, c := range cands[1:] {
		if c.Severity > best.Severity ||
			(c.Severity == best.Severity && leakPriority(c.Rule) < leakPriority(best.Rule)) {
			best = c
		}
	}
	return best
}

// newestFactAt 取最新一条事实的时间（用零时间兜底，防全零时间 panic）。
func newestFactAt(facts []KeyUse) time.Time {
	var newest time.Time
	for _, f := range facts {
		if f.At.After(newest) {
			newest = f.At
		}
	}
	return newest
}

// factsInWindow 过滤出窗口内的事实（At 为零的视为「刚发生」，保留）。
// 为什么要零时间保留：调用方构造 KeyUse 时可能只有 IP/UA 没有时间戳
// （例如从 request_logs 拿不到精确时间的旧记录），丢掉会让误报变漏报。
func factsInWindow(facts []KeyUse, now time.Time, win time.Duration) []KeyUse {
	out := make([]KeyUse, 0, len(facts))
	for _, f := range facts {
		if f.At.IsZero() || now.Sub(f.At) <= win {
			out = append(out, f)
		}
	}
	return out
}

// distinctSources 收集窗口内出现过的 IP 与 UA（空值忽略，避免把缺 UA 当来源）。
func distinctSources(facts []KeyUse) (ips map[string]bool, uas map[string]bool) {
	ips = map[string]bool{}
	uas = map[string]bool{}
	for _, f := range facts {
		if ip := normalizeIP(f.IP); ip != "" {
			ips[ip] = true
		}
		if ua := normalizeUA(f.UA); ua != "" {
			uas[ua] = true
		}
	}
	return ips, uas
}

// countNewIPs 统计短窗内的新 IP（不在 known 里、也没在保留期内见过）与老 IP。
func countNewIPs(facts []KeyUse, known map[string]time.Time, retention, burstWin time.Duration, now time.Time) (newIPs, oldIPs int) {
	newSet := map[string]bool{}
	oldSet := map[string]bool{}
	for _, f := range facts {
		if f.At.IsZero() || now.Sub(f.At) > burstWin {
			continue
		}
		ip := normalizeIP(f.IP)
		if ip == "" {
			continue
		}
		if seenAt, ok := known[ip]; ok && now.Sub(seenAt) <= retention {
			oldSet[ip] = true
			continue
		}
		newSet[ip] = true
	}
	return len(newSet), len(oldSet)
}

// normalizeIP 归一 IP：合法地址取规范文本，不合法回退原串（去空白、小写）。
// 为什么用 netip 而不是手写解析：IPv6 有压缩形式（::1 vs 0:0:0:0:0:0:0:1），
// 手写规则会把同一地址算成两个来源造成误报。
func normalizeIP(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if addr, err := netip.ParseAddr(s); err == nil {
		return addr.String()
	}
	// 可能是带端口的 host:port（日志/remoteAddr 来源）——只取主机部分再解析
	if i := strings.LastIndex(s, ":"); i > 0 && !strings.Contains(s, "::") {
		if addr, err := netip.ParseAddr(s[:i]); err == nil {
			return addr.String()
		}
	}
	return strings.ToLower(s)
}

// normalizeUA 归一 UA：去首尾空白、折叠连续空白、限制长度。
// 为何折叠空白：UA 里的排版差异不该被当成不同来源（否则同一浏览器会误报）。
func normalizeUA(raw string) string {
	s := strings.Join(strings.Fields(raw), " ")
	if len(s) > 256 {
		s = s[:256]
	}
	return s
}

// KeyLeakDetail 命中结果 → 可写入 risk_events.detail 的脱敏上下文 JSON。
// 只含规则码/计数/原因，**绝不含 Key 明文**；原因文案本身也不拼 Key。
func KeyLeakDetail(hit *KeyLeakHit) map[string]any {
	if hit == nil {
		return nil
	}
	return map[string]any{
		"rule":     hit.Rule,
		"reason":   hit.Reason,
		"ip_count": hit.IPs,
		"ua_count": hit.UAs,
		"new_ips":  hit.NewIPs,
		"old_ips":  hit.OldIPs,
	}
}

// IsKeyLeakHit 便捷判断：命中的规则码是否属于泄露类（供调用方做分支）。
func IsKeyLeakHit(rule string) bool {
	switch rule {
	case LeakRuleMultiIP, LeakRuleMultiUA, LeakRuleBurstNewIP, LeakRuleIPAndUABoth:
		return true
	}
	return false
}

// KeyUseIPKey 把任意 IP 文本归一成「同一来源」的键（供调用方维护已知 IP 表）。
// 导出它是为了让 app 层记录「已见 IP」时与规则内部使用同一套归一化口径，
// 否则 2001:db8::1 与 2001:0db8::1 会各记一次、被误当两个新 IP。
func KeyUseIPKey(raw string) string { return normalizeIP(raw) }
