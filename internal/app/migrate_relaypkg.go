// 本文件由 migrate.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

// schemaMigrationsRelayPkg 反代账号行「额度包」显示开关的迁移项（2026-11-26）。
//
// 为什么独立成文件：migrate.go 追加这一块后超过 200 行硬上限，
// 而这段语义自成一类（反代渠道的**查看偏好**，与其它列无关），
// 拆出来既满足行数约束，也让「额度包开关存哪两列」一眼可查。
// 由 migrate_part3.go 与 schemaMigrationsCore 顺序合并执行。
var schemaMigrationsRelayPkg = []schemaColumn{
	// 2026-11-26：反代账号行「额度包」显示开关（渠道级，两列）。
	//
	// 需求：上游返回额度包明细时，管理员要能控制它在账号行里怎么显示：
	//   ① 是否显示额度包（默认开）
	//   ② 是否隐藏用完的额度包（默认开，且必须先开①才有意义）
	//
	// 为什么是渠道级而不是账号级：这是「查看偏好」，同一渠道下各账号的
	// 额度包结构由上游决定，逐账号配一遍纯属重复劳动；管理员想的是
	// 「这个渠道的包我要不要看、要不要看用完的」。
	//
	// 为什么存 api_sources 而不是 relay_account_state：
	//   relay_account_state 按 (source_id, account_key) 一行，渠道级偏好
	//   存那里会变成「每账号冗余一份」，且新账号要额外初始化，容易漂移。
	//
	// 默认值都用 1（开）：老数据无需回填即得到「显示、且只显示还有剩余的包」，
	// 这正是最有用的默认——用完的包只剩噪音。
	{
		Table: "api_sources", Column: "credits_pkg_show",
		DDL: "tinyint(4) NOT NULL DEFAULT '1' COMMENT '1=账号行显示额度包明细 0=不显示'",
		Why: "上游返回额度包时，管理员需要能关掉这块明细（版面/关注点），关掉后账号行只留剩余积分",
	},
	{
		Table: "api_sources", Column: "credits_pkg_hide_used",
		DDL: "tinyint(4) NOT NULL DEFAULT '1' COMMENT '1=隐藏已用完的额度包 0=全部显示（仅在 credits_pkg_show=1 时生效）'",
		Why: "用完的额度包只是噪音；默认隐藏，需要核对历史消耗时可关掉它看全量",
	},
}
