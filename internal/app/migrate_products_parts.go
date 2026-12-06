// 商品「分项额度」三列的增量迁移（2026-12-06）。
//
// ## 为什么商品表也必须分项
//
// 额度包侧已经拆成三项独立扣减（见 usergrant/store_consume_parts.go），
// 但发货时的额度来源是 products 表——那张表只有一列 token_limit。
// 于是买新包的用户拿到的批次三项全 0，被 usergrant.HasParts 判成
// **历史包**，回落单列口径：功能对新买家等于没上线（不会算错，
// 但分项扣减、分项展示、跨模型分项倍率全部不生效）。
//
// 所以商品表必须能描述「这个包的三项额度各是多少」，发货时原样抄进
// 额度包批次。口径见 docs/token-plan/产品规则总纲.md 第三、四节。
//
// ## 为什么默认 0 而不是按 90/8.5/1.5 回填
//
// 与 migrate_grant_parts.go 同一条理由，且后果更直接：回填等于**在迁移
// 瞬间把所有存量商品改成分项商品**，于是老用户下次买同一个包，扣减
// 口径从「未命中+输出+缓存/10」变成三项独立扣，速度差数倍，而商品页
// 上的额度数字一个字都没变——运营无从解释。
//
// 保持 0 = 历史商品（发货仍写单列 token_limit），新商品由管理员显式
// 填写三项，两种商品在货架上并存，是本次改造唯一安全的灰度方式。
//
// ## 与 token_limit 的关系
//
// token_limit 仍然保留并继续维护：它是展示与旧逻辑的入口（用户端
// 「约合多少 token」、按量对比、封顶），分项三项是发货的事实来源。
// 写入时由 productwrite.go 的 productWithPartsMirror 把三项之和镜像进
// token_limit，避免两处各自维护导致「展示 2500 万、发货 0」。
package app

// schemaMigrationsProductParts 商品分项额度三列
//
// 由 init 追加到 schemaMigrationsCore 末尾（与 migrate_grant_parts.go 同一
// 范式），由 migrate_part3.go 的 RunMigrations 统一执行，幂等（先查
// information_schema 再 ADD COLUMN）。
var schemaMigrationsProductParts = []schemaColumn{
	{
		Table: "products", Column: "tokens_hit",
		DDL: "bigint(20) NOT NULL DEFAULT '0' " +
			"COMMENT '分项额度：缓存命中输入(三项全 0=历史商品，发货按单列 token_limit)'",
		Why: "没有这一列，发货只能写单列额度，新卖的包三项全 0 会被判成历史包，" +
			"分项扣减对新买家完全不生效",
	},
	{
		Table: "products", Column: "tokens_miss",
		DDL: "bigint(20) NOT NULL DEFAULT '0' " +
			"COMMENT '分项额度：缓存未命中输入'",
		Why: "未命中输入单价是命中输入的 52 倍，与命中混在单列里无法按分项" +
			"各自独立扣减，跨模型倍率也就无从应用",
	},
	{
		Table: "products", Column: "tokens_out",
		DDL: "bigint(20) NOT NULL DEFAULT '0' " +
			"COMMENT '分项额度：输出'",
		Why: "输出是最贵的分项，也是用户最容易先用尽的一项；不单列就无法在" +
			"发货时给出正确的输出上限，包会提前停摆或超额放行",
	},
}

func init() {
	schemaMigrationsCore = append(schemaMigrationsCore, schemaMigrationsProductParts...)
}
