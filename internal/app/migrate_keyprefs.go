// 密钥「偏好类」字段的增量迁移（每分钟上限 / 超长处置）。
//
// 从 migrate.go 拆出：加完这两条后原文件 279 行，超 240 死线。
// 拆分依据是**字段归属**——这里只放 client_keys 上「用户可自选偏好」
// 的列，权限类列（key_tiers / tier_locked / key_type）仍在 migrate.go。
package app

// schemaMigrationsKeyPrefs 密钥偏好类迁移项
//
// 由 init 追加到 schemaMigrationsCore 末尾，保证执行顺序在原表结构之后。
var schemaMigrationsKeyPrefs = []schemaColumn{
	// 2026-11-29：密钥级「接受降智」开关。
	//
	// 需求原话：「必须要用户在密钥那里打开了接受降级开关，才砍。要不然就是默认拒绝」。
	// 此前只有全局 settings.context_trim_accept，用户无权自选，超长时一律
	// 静默裁剪且照常扣费，用户只感觉「AI 忘了我前面说的话」。
	//
	// 三态（用 tinyint 而不是 bool，因为要区分「没表态」与「明确关闭」）：
	//
	//	-1 → 跟随全局 settings.context_trim_accept（默认，存量密钥行为不变）
	//	 0 → 该密钥明确拒绝裁剪（超长一律报错，即使全局开了）
	//	 1 → 该密钥明确接受裁剪（超长自动砍历史放行，即使全局关了）
	{
		Table: "client_keys", Column: "trim_accept",
		DDL: "tinyint(4) NOT NULL DEFAULT '-1' COMMENT '超长处置：-1=跟随全局 0=拒绝(报错) 1=接受(裁剪放行)'",
		Why: "超长请求是否允许静默裁剪应由用户按密钥自行决定，全局一刀切会让「不想降智」的用户被静默砍历史",
	},

	// 2026-11-29：密钥级每分钟请求上限（0=按用户等级取默认值）。
	//
	// 与 daily_limit 的区别：daily_limit 管「一天能调多少次」，本字段管
	// 「一分钟能调多少次」——后者防的是瞬时刷爆（脚本循环、并发打满），
	// 前者防的是长期超额。
	//
	// 与上游限流的区别（需求方明确强调，勿混淆）：
	//
	//	上游限流  → 上游嫌我们太快，程序自动换账号，目的是「保证能调通」
	//	本字段    → 我们嫌用户太快，直接拒绝，目的是「保护自己的服务」
	//
	// 两套机制独立存在，互不替代。
	{
		Table: "client_keys", Column: "rpm_limit",
		DDL: "int(11) NOT NULL DEFAULT '0' COMMENT '每分钟请求上限，0=按用户等级默认值，-1=不限'",
		Why: "daily_limit 只能防长期超额，无法防瞬时刷爆；每分钟维度需要独立字段，且允许按密钥覆盖等级默认值",
	},

	// 2026-11-26：密钥档位「锁定」开关。
	//
	// 背景（真实故障）：`key_tiers` 同时承担了两种语义，代码却当成一种：
	//
	//	A. 默认值——建密钥时用户权限就是免费档，存了 1，用户并没有主动限制
	//	B. 主动限制——用户有高级额度，自己只想让这把密钥用免费档
	//
	// 运行时 `EffectiveTierMask = key_tiers & (base|extra)` 把 A 也当硬限制，
	// 于是**管理员发额度后，所有已存在的密钥立即失效**（它们建的时候还没有那个
	// 档位），管理员完全想不到「还要回去逐把改密钥」，额度永远消耗不掉。
	//
	// 新语义：tier_locked=0（默认）→ 密钥随用户权限+额度走，额度一发即生效；
	// tier_locked=1 → 用户显式勾了「限制此密钥档位」，严格按 key_tiers。
	// 默认 0 保证历史数据无需迁移，且旧行为（自我限制）通过勾选开关仍可保留。
	{
		Table: "client_keys", Column: "tier_locked",
		DDL: "tinyint(4) NOT NULL DEFAULT '0' COMMENT '1=该密钥显式锁定档位(key_tiers 生效) 0=跟随用户等级+额外额度'",
		Why: "不锁定则密钥随用户权限自动放宽，管理员发额度后无需逐把改密钥；锁定则保留「免费专用密钥」的自我限制能力",
	},
}

func init() {
	schemaMigrationsCore = append(schemaMigrationsCore, schemaMigrationsKeyPrefs...)
}
