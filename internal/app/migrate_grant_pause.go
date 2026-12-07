// 额度包「输出防护」六列的增量迁移（2026-12-07）。
//
// ## 为什么要这六列（需求原话）
//
// 「如果买家的输出占比超过 0.6% 就开始记录详细请求并标记可疑；
//   输出 token 达到该包额度的 1% 就暂停这个包。」
//
// 判据的分子是「这份包已经用掉多少输出 token」，分母是「这份包自己的额度」。
// 前者此前只存在于分项包的 token_used_out 列，而 24 个在售包全是合计池
// （三项额度列全 0），走的是单列扣减路径——那条路径**从不写输出列**。
// 于是规则在占绝大多数的包上完全不生效，而且没有任何报错。
//
// ## 为什么状态位与用量同表而不是另起一张表
//
// 暂停是「扣减的后果」，必须与扣减在**同一个事务**里落库（见
// usergrant/store_consume_out.go）。跨表事务在失败时会产生「扣了但没暂停」
// 的中间态，而这种缺口既没有日志、也不体现在任何计数上，只能靠人翻库发现。
//
// ## 为什么默认值全是「未暂停 / 未可疑 / 基线 0」
//
// 迁移只加列不回填，存量批次因此一律「未暂停」。这是唯一安全的灰度方向：
// 若按历史已用输出直接判一遍，一批正常用户在升级瞬间被集体停用，
// 而他们什么都没做错——那是比漏判严重得多的事故。
package app

// schemaMigrationsGrantPause 额度包的输出防护六列
//
// 由 init 追加到 schemaMigrationsCore 末尾（与 migrate_grant_parts.go 同一范式），
// 由 migrate_part3.go 的 RunMigrations 统一执行，幂等（先查 information_schema）。
var schemaMigrationsGrantPause = []schemaColumn{
	{
		Table: "user_extra_grant_batches", Column: "pause_state",
		DDL: "tinyint(1) NOT NULL DEFAULT '0' " +
			"COMMENT '输出防护：1=已暂停(不参与扣减，额度与有效期不动)'",
		Why: "没有这一列，输出超标的包无法被停用；只能靠扣额度来止损，" +
			"而误判后要人工补发——那才是真正的资损与客诉来源",
	},
	{
		Table: "user_extra_grant_batches", Column: "pause_at",
		DDL: "datetime DEFAULT NULL COMMENT '输出防护：暂停时刻'",
		Why: "排查「这个包什么时候被停的」只能靠它；" +
			"没有时间点就无法判断用户是否在暂停后继续尝试调用",
	},
	{
		Table: "user_extra_grant_batches", Column: "pause_reason",
		DDL: "varchar(200) NOT NULL DEFAULT '' COMMENT '输出防护：暂停原因'",
		Why: "自动暂停与人工暂停的处理方式不同（前者要核实用量，" +
			"后者往往只是临时措施），没有原因列后台无法区分",
	},
	{
		Table: "user_extra_grant_batches", Column: "pause_base_out",
		DDL: "bigint(20) NOT NULL DEFAULT '0' " +
			"COMMENT '输出防护：输出基线(恢复时抬到当时的 token_used_out)'",
		Why: "没有基线，管理员点「恢复」后用户下一次调用立刻再次越线，" +
			"表现为「点了恢复一刷新又暂停了」，恢复功能等于失效",
	},
	{
		Table: "user_extra_grant_batches", Column: "suspicious",
		DDL: "tinyint(1) NOT NULL DEFAULT '0' " +
			"COMMENT '输出防护：1=曾达到可疑阈值(0.6%)'",
		Why: "可疑要留痕但不能停用：正常用户偶尔写长文也会越线，" +
			"没有这一列就无法在事后筛出「值得看一眼」的账号",
	},
	{
		Table: "user_extra_grant_batches", Column: "suspicious_at",
		DDL: "datetime DEFAULT NULL COMMENT '输出防护：首次标记可疑时刻'",
		Why: "标记时刻是判断「最近是否还在异常」的唯一依据；" +
			"缺了它，三个月前的一次长文与今天的一次刷量看起来完全一样",
	},
}

func init() {
	schemaMigrationsCore = append(schemaMigrationsCore, schemaMigrationsGrantPause...)
}
