// 每分钟请求限速（主动限流，保护本站）。
// 豁免：205 行（200 目标线之上，240 死线之下）。原因：RPMLevelDefault / RPMLimitFor / RPMExceeded / rpmExceededOnly / rpmHit 是同一套「账号维度 + IP 维度共用等级阈值」的限速实现，计数键格式与阈值来源必须同处一处。
// 已确认：无重复代码（check-duplicates.sh 已跑，本文件无真重复函数）、职责单一、无法按子流程继续拆。
//
// ## 与「上游限流应对」的区别（需求方明确强调，勿混淆）
//
//	上游限流应对（failover/cooldown）：
//	    上游嫌我们太快 → 自动换账号重试 → 目的：保证用户能调通
//	本文件（每分钟限速）：
//	    我们嫌用户太快 → 直接拒绝并告知 → 目的：保护本站不被刷爆
//
// 两者独立存在，互不替代：上游限流再完善，也拦不住一个脚本每分钟打一万次
// （每次都能被成功转发到某个上游账号）；本文件再严格，也解决不了上游
// 对单账号的并发/频次限制。
//
// ## 为什么账号与 IP 用同一套规则
//
// 需求原话：「IP 限速等于等级限速，也就是同一套规则；账号级可以通过多开
// 账号绕过，再加上 IP 之后双重锁定」。
//
// 所以两个维度**共用同一个等级阈值**，只是计数键不同：
//
//	账号维度 key = rpm:key:<keyID>  → 防单密钥刷爆
//	IP   维度 key = rpm:ip:<真实IP>  → 防同一人多开密钥绕过
//
// 任一超限即拒绝（取更严的那个），这样「多开账号」也无法突破 IP 上限。
//
// **两个维度共用同一个阈值，且该阈值取自当前请求者的「生效档位」**
// （需求方 2026-12-02 定「按等级」，2026-12-03 扩展为「按生效档位」）：
//
//	初级用户调最高档模型 → 仍按初级（10 次/分）限速，不因调了贵模型而放宽
//	初级用户买了**付费**额度包 → 按包内档位限速（付了钱就该爽用）
//	初级用户拿了**赠送**额度包 → 仍按初级限速（包只开模型权限，不提速）
//	多账号共用同一出口 → IP 桶按**各自生效档位**分别判定，不会合并成一份配额
//
// 「生效档位」= max(用户等级, 有效付费包的最高档位)，见 rpmtier.go。
// 注意这是 **2026-12-03 推翻旧口径** 的结果：本文件原有一段注释写着
// 「额度包只能让用户调用更高档的模型，不改变限流档位」，那是 2026-11-30
// 的判断，理由是「买一个额度包就能绕过限速」。本次需求把额度包拆成
// 赠送/付费两类后，该顾虑只对赠送包成立——付费包本就该享受对应限速，
// 否则等于卖了个假货。旧口径若保留，读代码的人会以为现在是防绕过设计，
// 从而在排查「付费用户限速没变」时找错方向。
//
// 为什么 IP 维度不单独设常量：本维度存在的目的就是「防多开账号」。
// 若给 IP 一个固定的高阈值，多开账号的人只要让每个账号都低于 IP 阈值
// 就能整体突破账号维度——那正是 IP 维度要堵的洞。共用等级阈值意味着
// 「一个 IP 上所有账号合计的可达上限 = 其中最宽松那个账号的等级阈值」，
// 多开只能拿到与单账号相同的总配额，防绕过的语义才成立。
//
// ## 真实 IP 从哪来
//
// 生产是 FRP 内网穿透（见 frp_ip.go），ResolveClientIP 会从
// X-Forwarded-For 里取 frps 写入的权威值。取不到时退化为来源地址，
// 此时 IP 维度会退化成「所有人共用一个键」——所以调用方必须传
// ResolveClientIP 的结果，不能直接用 RemoteAddr。
package app

import "time"

// SettingRPMLevelPrefix 各级别每分钟默认上限的 settings 键前缀
//
// 实际键名形如 rpm_level_0 / rpm_level_1 / rpm_level_2 / rpm_level_3。
// 取 -1 表示该级别不限制。
const SettingRPMLevelPrefix = "rpm_level_"

// rpmDefaults 各等级默认每分钟上限（settings 未配置时使用）
//
// **2026-12-04 两级**（需求方选定 4A）：
//
//	免费 10  —— 正常试用够用，脚本刷立刻撞墙
//	付费 60  —— 编程工具一轮 agent 循环会并发多个请求，10 会直接卡死
//
// ## 为什么付费档不再是「不限（-1）」
//
// 旧体系里最高等级 = 不限。两级体系下若付费档也不限，那么**任何买过
// 1 元额度包的人都能拿到无限并发**——限速这道「防滥用」的闸门就废了，
// 而限速正是我们唯一能防「一个密钥卖 20 个人」的手段（成本来自并发，
// 不来自总量，见 docs/pricing-audit 的成本分析）。
//
// 60 是折中：Claude Code / Cursor 这类工具的正常峰值在 20-40 次/分，
// 60 留了余量；而把它挂到共享池卖给多人时会立刻撞墙。
//
// 这些只是**兜底默认**：管理员可在后台逐级修改，也可给单把密钥
// 设 rpm_limit 覆盖（见 RPMLimitFor）。
// ## 2026-12-08：改按「生效档位」取值，不再按用户等级
//
// 需求方原话：「限速的话，最高级把限速降一降。10 20 30 45 差不多」。
//
// 用户等级已恒定为 1（见 levels.go 的 2026-12-08 说明），若限速仍按等级，
// 所有人都是同一个值——买高档包拿不到任何速度好处，包就失去卖点。
//
// 所以阈值改为按**生效档位**取（初级/中级/高级/最高），与包倍率、
// 跨档倍率同一条轴：买高档包 = 付更多钱 + 拿更宽限速 + 用更好的模型。
// 这三件事必须绑在一起，否则「高档包为什么贵」讲不清。
//
// 最高档从 60 降到 45：它的池子最小（只有三四个源），而包额度
// 又最贵，把并发压一点，池子才扛得住。
//
// 下标即档位序号（0..3，见 SingleTierOf），不再与 LevelFree/LevelPaid 对应。
// 后台键名仍是 rpm_level_N（见 adminrpmsettings.go），改的是**语义**：
// 从「第 N 级用户」变成「第 N 档」。
var rpmDefaults = map[int]int{
	0: 10, // 初级
	1: 20, // 中级
	2: 30, // 高级
	3: 45, // 最高
}

// RPMLevelDefault 某档位的每分钟默认上限（-1 = 不限）
//
// 参数是**档位序号**（0..3），不是用户等级（见 rpmDefaults 的 2026-12-08 说明）。
// 函数名保留 Level 字样只为不牵动后台设置接口与键名（rpm_level_N），
// 语义已从「第 N 级用户」变成「第 N 档」。
func (a *App) RPMLevelDefault(tier int) int {
	def, ok := rpmDefaults[tier]
	if !ok {
		def = rpmDefaults[0] // 越界按初级处理，宁可严不放过
	}
	// 后台配置优先；键不存在时用上面的兜底值
	if a.DB == nil || a.l1 == nil {
		return def
	}
	return a.SettingInt(SettingRPMLevelPrefix+Itoa(tier), def)
}

// RPMLimitFor 本次请求实际生效的每分钟上限（-1 = 不限）
//
// 阈值来自「生效档位」，而生效档位**只看用户等级**（免费 0 / 付费 1），
// 额度包一律不参与——买了多少、还剩多少都不影响限速（2026-12-04 口径，
// 推翻 2026-12-03 的「付费包提档」）。理由见 rpmtier.go 文件头：
// 限速防的是滥用，额度管的是计量，两者正交。
//
// 判定见 rpmtier.go 的 EffectiveRPMLevel。
//
// 为什么不因「密钥调用了更高档模型」而放宽：模型档位只决定计费倍率
// （见 crosstier.go），与限速无关。只有**付费**额度包才提档，
// 赠送包不提——理由见文件头与 rpmtier.go 的口径说明。
func (a *App) RPMLimitFor(c *Client) int {
	if c == nil {
		return -1
	}
	// 用户级免限速（2026-12-06）：必须在等级判定之前——这类账号与普通
	// 付费用户同等级，按等级算一定是 20/分，只有账号标记能区分。
	// 返回 -1 而非大数：-1 让 IP 维度也一并放行（见 rpmlimit.go 文件头）。
	if a.UserRPMUnlimited(c) {
		return -1
	}
	// 密钥级限速已于 2026-11-30 下线：client_keys.rpm_limit 保留只为兼容
	// 存量数据，这里不读取——否则老密钥的残留值会让界面与实际口径对不上。
	return a.RPMLevelDefault(a.EffectiveRPMLevel(c))
}

// RPMExceeded 检查并消耗一次配额；超限返回需要等待的秒数（0 = 放行）
//
// 计数用 Redis 的「分钟桶 + 原子自增」，键含分钟号，天然按分钟过期。
// Redis 不可用时**放行**（不因为缓存故障把全站锁死），但会退化为不限。
func (a *App) RPMExceeded(c *Client, clientIP string) int {
	if c == nil {
		return 0
	}
	limit := a.RPMLimitFor(c)
	if limit <= 0 {
		return 0 // 不限
	}
	minute := a.Now().Format("200601021504")
	keyCKey := "rpm:key:" + Itoa(c.KeyID)
	ipCKey := ""
	if clientIP != "" {
		ipCKey = "rpm:ip:" + clientIP
	}

	// **先判断两个维度，都通过才计数**（2026-11-29 修正）。
	//
	// 原实现是「账号维度自增并判断 → 通过则 IP 维度自增并判断」，问题在于：
	// 一次请求会同时消耗两个维度的配额，于是实际阈值被腰斩——设 10 次/分
	// 时第 6 次就撞墙（因为 IP 维度也在涨），实测第 13 次才拦是因为每次
	// 测试换了 IP，反而把账号维度单独暴露出来。
	//
	// 现在：两个维度先查（只读），任一超限即拒绝且**不计数**；
	// 都通过才各自 +1。这样「10 次/分」就是真的 10 次。
	if a.Cluster {
		if !a.admitRPM(minute, keyCKey, ipCKey, limit) {
			return secondsToNextMinute(a.Now())
		}
		return 0
	}
	if a.rpmExceededOnly(keyCKey, minute, limit) {
		return secondsToNextMinute(a.Now())
	}
	if ipCKey != "" && a.rpmExceededOnly(ipCKey, minute, limit) {
		return secondsToNextMinute(a.Now())
	}
	a.rpmHit(keyCKey, minute)
	if ipCKey != "" {
		a.rpmHit(ipCKey, minute)
	}
	return 0
}

// rpmExceededOnly 只读判断该维度是否已到上限（不计数）
//
// 为什么要拆成「只读判断 + 单独计数」两步：一次请求要同时检查账号与 IP
// 两个维度，若检查本身带副作用，两个维度会互相消耗配额，实际阈值腰斩。
func (a *App) rpmExceededOnly(key, minute string, limit int) bool {
	if a.Redis == nil {
		return false // 无 Redis：放行（宁可少限，不可误锁全站）
	}
	v, err := a.Redis.Get(key + ":" + minute)
	if err != nil || v == "" {
		return false // 缓存故障或本分钟还没请求过
	}
	return atoiSafe(v) >= limit
}

// rpmHit 单个维度计数 +1
//
// 用 Lua 保证 INCR 与 EXPIRE 的原子性：先自增再设过期，若中间失败会留下
// 永不过期的键，把该用户永久锁死。Lua 在 Redis 内单线程执行，不会被打断。
func (a *App) rpmHit(key, minute string) {
	if a.Redis == nil {
		return
	}
	// TTL 120 秒：比一分钟窗口多留一分钟，避免边界上刚好过期导致计数提前归零
	a.Redis.IncrWithTTL(key+":"+minute, 120)
}

// secondsToNextMinute 距下一分钟还有多少秒（至少 1，避免返回 0 被当成放行）
func secondsToNextMinute(now time.Time) int {
	s := 60 - now.Second()
	if s <= 0 {
		return 1
	}
	return s
}
