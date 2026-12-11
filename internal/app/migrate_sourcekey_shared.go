// 上游账号（source_keys）「共享号」标记的增量迁移（2026-12-11）。
//
// ## 需求原话
//
// 「我刚才去接码平台弄了一堆号过来，但是那个号的话它是属于共享号，
// 所以需要提前消耗那个账号。之后再消耗我自己的固定账号。」
//
// ## 为什么是布尔标记而不是优先级数字
//
// 第一版设计打算给每个账号一个 priority 数字（越小越先用），与源的
// priority 同语义。需求方最终选了更简单的形态：**只区分「共享号」与
// 「非共享号」**，共享号永远先用。理由是这个区分只有一个维度——
// 买的临时号要尽快烧掉，自己的固定号不着急。多一个数字输入框，
// 后台每加一个账号就要多填一次，而实际只有两档。
//
// 语义收在 source_keys.shared：
//
//	1 → 共享号：只要它还能用（没被限流/额度/积分跳过），就排在所有
//	    非共享号前面先消耗
//	0 → 普通账号（默认，含全部存量行）
//
// 与源的 priority 不同，这个标记**不跨源比较**：它只决定「同一个源内部
// 先试哪一把」，源之间的先后仍由 api_sources.priority 决定。
package app

// schemaMigrationsSourceKeyShared 账号共享号标记
var schemaMigrationsSourceKeyShared = []schemaColumn{
	{
		Table: "source_keys", Column: "shared",
		DDL: "tinyint(4) NOT NULL DEFAULT '0' COMMENT '共享号：1=优先消耗（接码平台的临时号） 0=普通账号'",
		Why: "接码平台的共享号要优先烧掉，否则固定账号先被用光，买来的临时号白白过期",
	},
}

func init() {
	schemaMigrationsCore = append(schemaMigrationsCore, schemaMigrationsSourceKeyShared...)
}
