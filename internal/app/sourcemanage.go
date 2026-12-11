// 用户自有 API 源的增删改。
//
// 对齐 PHP api/user-routes/source-manage.php。用户端是主要攻击面，因此：
//   - base_url / balance_url 必须过 SSRF 校验（UrlGuardError）
//   - 密钥落库前必须 AES-256-GCM 加密（KeyEncrypt，fail-closed）
//   - 只能操作 user_id = 自己 的源（归属校验，防 IDOR）
package app

// SaveSourceInput 源保存入参
type SaveSourceInput struct {
	ID           int
	UserID       int
	Name         string
	BaseURL      string
	Protocol     string
	BalanceURL   string
	Priority     int
	Status       int
	UseProxy     int
	Models       []string
	VisionModels []string
	ModelMap     map[string]string
	// 模块 F：源内模型名 → 对外别名；多个源填同名别名即组成故障转移组
	ModelAliases map[string]string
	ExtraHeaders map[string]string
	RateLimit    string
	Keys         []SourceKeyInput
	// SessionAffinity / KeyExclusive 防风控三态（-1 跟随全局 / 0 关 / 1 开）
	//
	// 2026-11-23 修复：这两个字段前端（source-modal-relayentry.js）早就在提交，
	// 但本结构体不接、SQL 也不写这两列 → **渠道弹窗里选「开启」保存后
	// 实际仍是 -1（跟随全局）**，而全局默认是关，于是会话粘性/密钥独占
	// 看起来「明明开了却没生效」。用户日志里同一会话的密钥在多个账号间
	// 轮换，就是这条链路断掉的直接表现。
	//
	// 为什么还必须配 PreserveFeatureFlags（见下）：零值是 0，而 0 的语义是
	// 「强制关闭」不是「跟随全局」。调用方（用户端 source_save）的表单里
	// 根本没有这两个控件，字段缺省 → 结构体零值 0 → UPDATE 把用户的
	// 「跟随全局」悄悄改成「强制关」。用户端表单没有控件，读者永远无法
	// 从界面把它改回来，只能靠这条开关保护。
	SessionAffinity int
	KeyExclusive    int
	// 三档冷却时长（秒）：0 = 跟随全局/代码默认，>0 = 该源单独指定
	//
	// 与上面两个三态开关共用 PreserveFeatureFlags：用户端表单没有这些控件，
	// 若照写零值会把管理端配好的时长冲掉（0 虽表示跟随默认，
	// 但语义上仍应「不动」而不是「重置」）。
	KeyCooldownSec    int
	QuotaCooldownSec  int
	CreditCooldownSec int
	// QuotaCooldownFollowReset 额度冷却改为「锁到刷新整点」（1）而非固定时长（0）
	QuotaCooldownFollowReset int
	// PreserveFeatureFlags 为 true 时不写 session_affinity/key_exclusive 两列，
	// 保持库里原值。用于「表单里没有这两个控件」的调用方（用户端 source_save）。
	// 管理端有控件、必须能写，故它不设这个标记。
	PreserveFeatureFlags bool
}

// SourceKeyInput 上游密钥入参
type SourceKeyInput struct {
	ID      int
	Note    string
	Value   string
	Enabled int
	// Shared 共享号（1 = 优先消耗，0 = 普通账号）
	//
	// 用途：接码平台买的临时号要先烧掉，再消耗自己的固定账号
	// （见 failover_keyshared.go）。它只决定「同一个源内部先试哪一把」，
	// 不跨源比较——源之间的先后仍由 api_sources.priority 决定。
	Shared int
	// SharedSet 本次请求是否提交了 shared 字段
	//
	// 用户端弹窗没有这个控件（那是管理员采购侧的配置），不提交时
	// **必须保持库里原值**：否则用户改一次自己的源，管理员标好的共享号
	// 全部被静默清零，而界面看不出任何变化——正是本项目反复出现的
	// 「改了没生效 / 被悄悄覆盖」类缺陷。
	SharedSet bool
}

// SaveSourceResult 保存结果
type SaveSourceResult struct {
	ID  int
	Err string
	// Warnings 保存成功但值得提醒的事（不阻断保存）。
	// 典型场景：别名与本源另一个真实模型名撞车——那种配置不会报错，
	// 只是别名永远不会生效（真名优先），不提示用户会一直以为配好了。
	Warnings []string
}
