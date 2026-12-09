// 内容安全检测：人机恋 / 破甲（越狱）/ 用 AI 做违法的事（2026-12-08）。
//
// ## 为什么放在网关这一层，而不是「先发给上游再事后审」
//
// 需求原话：「只有检查通过了才发送给上游哈，检查速度一定要快」。
// 事后审意味着违规内容已经过了一遍上游、已经产生了成本与合规风险，
// 而且上游一旦留存日志，本站是提供方。所以检测必须在**发上游之前**，
// 且必须在**同步路径**上——不能是异步任务，否则请求早就发出去了。
//
// ## 为什么是关键词规则而不是调用另一个模型
//
// 同步路径上的延迟预算只有几毫秒。把内容再发给一个审核模型，等于每次
// 调用都多一次上游往返（几百毫秒到几秒），且那条链路本身也可能失败——
// 失败时是放行还是拦截？两种都不可接受。
//
// 关键词规则是**纯本地字符串运算**：一次请求只扫最近若干条消息的文本，
// 上限 6000 字符，微秒级。它不完美（漏报与误报都存在），所以定位是
// 「第一道闸 + 留证」：命中即拦下、把原始请求落盘、封禁账号，再由管理员
// 人工核实。规则表在 moderation_rules.go，是可审阅、可增删的数据。
//
// ## 作用域（需求原话：「可以大到全站，也可以细化到某个级别的某个源的
// 某个账号/密钥」）
//
// 检测范围由若干条「规则作用域」决定，一条作用域可以同时限定：
//
//	level      0 关闭 / 1 全站 / 2 指定源 / 3 指定源的指定档位
//	source_ids 源 id 白名单（level>=2 时生效）
//	tier_mask  档位掩码（level==3 时生效）
//	key_ids    上游账号（source_keys.id）白名单（非空时进一步收窄）
//
// **基线永远开着的两项**（需求方明确要求「默认检查每日发放的免费额度包
// 和麦块这个上游」）：
//
//	· 用了「每日免费额度」的调用
//	· 走「麦块」这个上游的调用
//
// 也就是说即使管理员把 level 设成 0（全站关闭），这两项照样检查。
// 它们由 moderationBaseline 单独判定，不受 level 影响。
package app

import (
	"strings"

	"aiapigo/internal/risk"
)

// ModerationLevel 检测范围级别
const (
	// ModLevelOff 关闭「全站」检测（基线两项仍然生效）
	ModLevelOff = 0
	// ModLevelGlobal 全站：所有请求都检查
	ModLevelGlobal = 1
	// ModLevelSource 只检查指定源（settings: moderation_source_ids）
	ModLevelSource = 2
	// ModLevelSourceTier 只检查指定源的指定档位（settings: moderation_tier_mask）
	ModLevelSourceTier = 3
)

// 设置项键名（全部走 settings 表，管理员后台可改，见 moderation_admin.go）
const (
	SettingModerationLevel        = "moderation_level"
	SettingModerationSourceIDs    = "moderation_source_ids"
	SettingModerationTierMask     = "moderation_tier_mask"
	SettingModerationKeyIDs       = "moderation_key_ids"
	SettingModerationAutoBan      = "moderation_auto_ban"
	SettingModerationBaseline     = "moderation_baseline"
	SettingModerationStrict       = "moderation_strict_uncovered"
	SettingModerationSessions     = "moderation_session_accumulation"
	SettingModerationDetectors    = "moderation_detectors"
	SettingModerationPackSources  = "moderation_pack_source_ids"
	SettingModerationPackBaseline = "moderation_pack_baseline"
	SettingModerationRefundTerms  = "moderation_refund_terms"
)

// ModerationConfig 检测配置（一次请求读一次，走 settings 的 5s 进程缓存）
type ModerationConfig struct {
	Level     int
	SourceIDs map[int]bool
	TierMask  int
	KeyIDs    map[int]bool
	// AutoBan 命中后是否立即封禁账号（0 = 只拦下并落盘，等管理员处置）
	AutoBan bool
	// Baseline 基线检测（免费日额度 + 麦块上游）是否开启，默认开
	Baseline bool
	// StrictUncovered 对无法完整解析或含未覆盖输入的请求拒绝发送。
	// 默认关：图片/附件等正常多模态请求不能因尚无 OCR 被全站误杀。
	StrictUncovered bool
	// SessionAccumulation 是否累计同会话直接证据。默认开，但只升级到 REVIEW。
	SessionAccumulation bool
	// Detectors 启用的检测模块。默认「结构 + 规则」。
	Detectors map[risk.Detector]bool
	// PackSourceIDs / PackBaseline 技术手册类模块的**定向启用范围**。
	//
	// 技术手册类（外挂/破解/逆向操作手册）必然误伤正常爬虫与安卓开发文档，
	// 所以它不跟随全站开关，只在管理员点名的上游或「每日免费额度」上生效。
	// 这样破甲包在这些高风险出口被拦住，普通用户不受影响。
	PackSourceIDs map[int]bool
	PackBaseline  bool
}

// DetectorList 把启用集合转成稳定顺序的字符串，供后台展示。
func DetectorList(set map[risk.Detector]bool) string {
	var parts []string
	for _, d := range risk.AllDetectors {
		if risk.Detector(d).Enabled(set) {
			parts = append(parts, string(d))
		}
	}
	return strings.Join(parts, ",")
}

// PackEnabledFor 技术手册类模块在本次请求上是否启用。
func (c ModerationConfig) PackEnabledFor(sourceID int, onFreeDaily bool, sourceName string) bool {
	if !c.Detectors[risk.DetectorPack] {
		return false
	}
	if c.PackBaseline && (onFreeDaily || isModerationBaselineSource(sourceName)) {
		return true
	}
	return c.PackSourceIDs[sourceID]
}

// ModerationConfigOf 读当前配置
//
// 默认值全部取「安全方向」：基线开、命中自动封禁开。
// 默认级别取 1（全站）——需求方要求「默认检查每日发放的免费额度包和
// 麦块这个上游」，而基线本身就覆盖了那两项；全站默认开是为了不让
// 管理员「装完就忘」导致裸奔。想只留基线，把 level 改成 0 即可。
func (a *App) ModerationConfigOf() ModerationConfig {
	c := ModerationConfig{
		Level:               a.SettingInt(SettingModerationLevel, ModLevelGlobal),
		TierMask:            a.SettingInt(SettingModerationTierMask, 0),
		SourceIDs:           parseIntSet(a.SettingGet(SettingModerationSourceIDs, "")),
		KeyIDs:              parseIntSet(a.SettingGet(SettingModerationKeyIDs, "")),
		AutoBan:             a.SettingInt(SettingModerationAutoBan, 1) == 1,
		Baseline:            a.SettingInt(SettingModerationBaseline, 1) == 1,
		StrictUncovered:     a.SettingInt(SettingModerationStrict, 0) == 1,
		SessionAccumulation: a.SettingInt(SettingModerationSessions, 1) == 1,
		Detectors:           risk.ParseDetectors(a.SettingGet(SettingModerationDetectors, "")),
		PackSourceIDs:       parseIntSet(a.SettingGet(SettingModerationPackSources, "")),
		PackBaseline:        a.SettingInt(SettingModerationPackBaseline, 0) == 1,
	}
	if c.Level < ModLevelOff || c.Level > ModLevelSourceTier {
		c.Level = ModLevelGlobal
	}
	return c
}

// parseIntSet 解析 "1,2,3" 形式的 id 集合（脏值忽略，不报错）
func parseIntSet(raw string) map[int]bool {
	out := map[int]bool{}
	for _, part := range splitAny(raw, ",， \t\r\n") {
		if n, ok := toIntStrict(part); ok && n > 0 {
			out[n] = true
		}
	}
	return out
}

// ModerationInScope 本次请求是否落在检测范围内
//
// 参数：
//
//	sourceID 本次选中的源（0 = 未知）
//	tier     实际使用的档位（-1 = 不限档位，按 -1 处理成「不匹配任何档位」）
//	keyIDs   该源当前可用的上游账号 id（按源缓存的 key 列表，可能为空）
//	onFreeDaily 本次是否由「每日免费额度」买单
//	sourceName  源名称（基线里用来认「麦块」）
//
// 判定顺序：基线 → 全站 → 指定源 → 指定源+档位。
// 任一命中即为「要检查」——方向是**宁可多查**：漏查的代价是违规内容
// 已经发出去了，多查的代价只是一次本地字符串扫描。
func ModerationInScope(c ModerationConfig, sourceID, tier int, keyIDs []int,
	onFreeDaily bool, sourceName string) bool {
	// 基线：每日免费额度包 / 麦块上游，永远检查（除非管理员显式关掉基线）
	if c.Baseline && (onFreeDaily || isModerationBaselineSource(sourceName)) {
		return true
	}
	switch c.Level {
	case ModLevelOff:
		return false
	case ModLevelGlobal:
		return true
	case ModLevelSource:
		// 账号白名单在这里才生效（2026-12-09 接线）：此前 moderationKeyHit
		// 写好了却没有任何调用方，后台填了白名单等于没填。
		return c.SourceIDs[sourceID] && moderationKeyHit(c, keyIDs)
	case ModLevelSourceTier:
		if !c.SourceIDs[sourceID] || !moderationKeyHit(c, keyIDs) {
			return false
		}
		if c.TierMask == 0 {
			return true
		}
		if tier < 0 || tier > 3 {
			return false
		}
		return c.TierMask&(1<<uint(tier)) != 0
	}
	return false
}

// moderationKeyHit 该源的可选账号里是否有落在 key 白名单内的
//
// ## 为什么用「可能用到」而不是「一定用到」判定
//
// 选哪个上游账号是在故障转移内部决定的（可能换好几次），请求发出前
// 只知道候选集合。若白名单里的账号**可能**被用到就检查，方向是安全
// 的（多查）；反过来「确定用到才查」意味着大部分请求根本不会被检查，
// 那这条细粒度作用域就等于没配。
//
// 白名单为空 = 不按账号收窄（返回 true，由上层其它条件决定）。
func moderationKeyHit(c ModerationConfig, keyIDs []int) bool {
	if len(c.KeyIDs) == 0 {
		return true
	}
	for _, id := range keyIDs {
		if c.KeyIDs[id] {
			return true
		}
	}
	return false
}

// isModerationBaselineSource 是否为基线必查的上游（需求方点名「麦块」）
//
// 按源**名称**匹配而不是 id：源 id 因环境而异（测试库/生产库不同），
// 写死 id 在换库后就会静默失效，而名称是管理员自己起的、跨库一致。
func isModerationBaselineSource(name string) bool {
	n := strings.TrimSpace(name)
	if n == "" {
		return false
	}
	return strings.Contains(n, "麦块")
}
