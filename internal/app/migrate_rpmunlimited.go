// 用户级「免限速」标记列（2026-12-06）。
//
// ## 为什么需要它
//
// 限速只由用户等级决定（免费/付费两级，见 app/rpmtier.go 的
// EffectiveRPMLevel）。运营账号、内部测试号、贡献者账号需要完全不受限，
// 但它们与普通用户一样是「付费」等级——把整个付费档改成 -1 会让所有
// 付费用户一起免限速，那是把闸门拆掉，不是给某个账号开小门。
//
// ## 为什么不复用 client_keys.rpm_limit
//
// 那一列已于 2026-11-30 下线（见 app/rpm.go 的 RPMLimitFor：代码明确
// 不再读取它，只为兼容存量数据保留）。复活它会与「限速只由档位决定」
// 的口径冲突，且密钥可以有多个，管理员要逐个设置才能达到账号级效果。
//
// ## 为什么用列而不是 settings 里存 uid 列表
//
// settings 存列表（如 "3,44"）有两个问题：
//   1. 删除用户后 uid 残留在字符串里，改用户名也看不出来是谁
//   2. 并发修改整串会互相覆盖
// 用列则天然跟随用户记录，删用户即消失，且能在后台用户列表里直接看到。
package app

// schemaMigrationsRPMUnlimited 用户级免限速标记
//
// 由 init 追加到 schemaMigrationsCore 末尾（与 migrate_grantkind.go 同一范式），
// 幂等（先查 information_schema）。
var schemaMigrationsRPMUnlimited = []schemaColumn{
	{
		Table: "users", Column: "rpm_unlimited",
		DDL: "tinyint(4) NOT NULL DEFAULT 0 " +
			"COMMENT '1=该用户不受每分钟限速约束（运营/内部账号）'",
		Why: "运营与内部账号需要完全免限速，但不能把整个付费档改成不限——" +
			"那会让所有付费用户一起失去保护",
	},
}

func init() {
	schemaMigrationsCore = append(schemaMigrationsCore, schemaMigrationsRPMUnlimited...)
}
