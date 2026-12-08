// 额度包「峰时已用量」列（2026-12-08）。
//
// ## 需求
//
// 需求方原话：「额度包均衡版制作时峰谷各占 50%，调用时也要记录好，
// 峰最多只能使用额度包总量的 50%，谷可以大于 50%，但总量不能超过额度包数量」。
//
// ## 为什么是「已用峰时量」而不是「剩余峰时量」
//
// 剩余量可以由「额度一半 - 已用峰时量」现算，多存一列就多一处可能与
// token_limit 漂移的数（管理员调高额度时，剩余峰时量必须跟着变，
// 而「已用」不需要变）。所以只存已用，上限永远现算。
//
// ## 为什么加在批次上而不是用户上
//
// 一份包就是一行批次（每次购买独立一行，见 grantbridge_part2.go 的
// AddBatch）。「峰时只能用这一份的一半」是**按包**的约束，不是按人；
// 加到用户上会让「买了两份包」的人共用一份 50% 预算，与需求不符。
//
// 默认 0：存量包（含所有全峰版）这一列恒为 0，且判据看备注里有没有
// 「峰谷各半版」——没有就不设峰时上限，行为与改造前逐字一致。
package app

// schemaMigrationsPeakShare 峰时用量列
var schemaMigrationsPeakShare = []schemaColumn{
	{
		Table: "user_extra_grant_batches", Column: "token_used_peak",
		DDL: "bigint(20) NOT NULL DEFAULT '0' " +
			"COMMENT '峰时已用额度 token（仅峰谷各半版受限：峰时用量不得超过本份额度的 50%）'",
		Why: "均衡版包要能算出「峰时还剩多少额度」；没有这一列就无法执行" +
			"「峰时最多用一半」的约束，均衡版的成本假设（峰谷各半）会立刻失效",
	},
}

func init() {
	schemaMigrationsCore = append(schemaMigrationsCore, schemaMigrationsPeakShare...)
}
