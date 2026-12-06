// 额度包「分项额度」六列的增量迁移（2026-12-06）。
//
// ## 为什么要分项（口径见 docs/token-plan/产品规则总纲.md 第三、四节）
//
// 旧模型只有一个 token_limit，扣减口径是「未命中 + 输出 + 缓存/10」的单列
// 折算。那个口径把三种价格差 176 倍（0.05 / 2.60 / 8.80 元每百万）的用量
// 压成一个数字，导致两件事都做不到：
//
//	① 卖包时无法分项列示（产品规则要求必须展示三项，不得混成一个综合数）
//	② 跨模型折算无法按分项执行（不同模型的分项价格差不同，混算必然错）
//
// 因此额度拆成三列上限 + 三列已用，扣减按分项各自独立推进。
//
// ## 为什么默认值必须是 0 而不是从 token_limit 回填
//
// 0 = 「这份包没有分项额度」，代码据此回落到旧的单列口径（见
// usergrant/grant.go 的 HasParts）。存量包全部保持 0 即**行为完全不变**，
// 这是本次改造唯一安全的灰度方式：新包走分项、老包走单列，两者并存。
//
// 反过来若迁移时按 90/8.5/1.5 把 token_limit 拆进三列，所有历史包的扣减
// 口径会在启动瞬间变掉——用户会看到「同样调用一次，额度掉得快了 5 倍」，
// 而运营方无从解释（因为额度数字本身没变）。
//
// ## 为什么已用三列也要一起加
//
// 只加额度列会让「已用」仍然挤在 token_used 一列里：分项扣减时无法回答
// 「这个包的输出额度用了多少」，Exhausted 判定只能靠总额度，于是出现
// 「输出额度早已耗尽但包还显示有剩余」——三项各自独立扣的前提就没了。
package app

// schemaMigrationsGrantParts 额度包分项额度与已用六列
//
// 由 init 追加到 schemaMigrationsCore 末尾（与 migrate_grantkind.go 同一范式），
// 由 migrate_part3.go 的 RunMigrations 统一执行，幂等（先查 information_schema
// 再 ADD COLUMN，见 migrate_part3.go 的 columnExists 分支）。
var schemaMigrationsGrantParts = []schemaColumn{
	{
		Table: "user_extra_grant_batches", Column: "token_limit_hit",
		DDL: "bigint(20) NOT NULL DEFAULT '0' " +
			"COMMENT '分项额度：缓存命中输入(三项全 0=历史包，回落单列 token_limit)'",
		Why: "没有这一列，命中输入只能按单列口径的缓存/10 折算，" +
			"与它 0.05 元每百万的真实售价差一个数量级，包内额度必然错标",
	},
	{
		Table: "user_extra_grant_batches", Column: "token_limit_miss",
		DDL: "bigint(20) NOT NULL DEFAULT '0' " +
			"COMMENT '分项额度：缓存未命中输入'",
		Why: "未命中输入占基础价 8.5% 权重、单价却是命中的 52 倍，" +
			"与命中混在一列时无法按分项折算非锚模型",
	},
	{
		Table: "user_extra_grant_batches", Column: "token_limit_out",
		DDL: "bigint(20) NOT NULL DEFAULT '0' " +
			"COMMENT '分项额度：输出'",
		Why: "输出单价最高(8.80)，且它是唯一「用户看不到上限」的分项；" +
			"不单列就无法在它耗尽时准确指出是哪一项不足",
	},
	{
		Table: "user_extra_grant_batches", Column: "token_used_hit",
		DDL: "bigint(20) NOT NULL DEFAULT '0' " +
			"COMMENT '已用：缓存命中输入'",
		Why: "只有额度列没有已用列时，分项扣减无处记账，" +
			"只能退回写 token_used 单列，分项上限立刻失去约束力",
	},
	{
		Table: "user_extra_grant_batches", Column: "token_used_miss",
		DDL: "bigint(20) NOT NULL DEFAULT '0' " +
			"COMMENT '已用：缓存未命中输入'",
		Why: "同上：三项各自独立扣减必须各自有已用计数，" +
			"否则「哪一项先耗尽」无法判断，跨模型倍率也就无从对账",
	},
	{
		Table: "user_extra_grant_batches", Column: "token_used_out",
		DDL: "bigint(20) NOT NULL DEFAULT '0' " +
			"COMMENT '已用：输出'",
		Why: "输出分项常是最先耗尽的一项；没有独立的已用计数，" +
			"「输出额度用完即停」这条产品规则无法落地",
	},
}

func init() {
	schemaMigrationsCore = append(schemaMigrationsCore, schemaMigrationsGrantParts...)
}
