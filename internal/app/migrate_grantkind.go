// 额度包「类型」列（kind）的增量迁移（2026-12-03）。
//
// 从 migrate.go 拆出：migrate.go 已 226 行，再塞一条迁移项会挤到 240 死线
// 附近。拆分依据是字段归属——这里只放 user_extra_grant_batches 上
// 「这份额度是赠送还是付费」这一列，与其它迁移项无关。
//
// 为什么必须区分赠送/付费（需求方 2026-12-03 口径，见
// docs/计费体系改造设计.md）：
//
//	赠送包 → 能调高档模型，但**限速仍按用户原等级**（防白嫖刷量）
//	付费包 → 限速按包内档位（用户付了钱就该爽用）
//
// 两者在**权限**上完全相同（都是把 tier_mask 并进用户可用档位）。
// 注意：kind 曾用于「付费包提限速」，该口径已于 2026-12-04 取消
// （见 app/rpmtier.go 文件头），现在 kind 只影响权限文案与统计，不影响限速。
//
// 默认值必须是 'gift'：存量数据全部按赠送处理，限速不提升 → 行为与改造前
// 完全一致。若默认 paid，所有历史额度包会突然把用户的限速档位顶上去，
// 那是一次无人预期的「免费提速」，且事后无法区分哪些包本该是付费的。
package app

// schemaMigrationsGrantKind 额度包类型列
//
// 由 init 追加到 schemaMigrationsCore 末尾（与 migrate_keyprefs.go 同一范式），
// 由 migrate_part3.go 的 RunMigrations 统一执行，幂等（先查 information_schema）。
var schemaMigrationsGrantKind = []schemaColumn{
	{
		Table: "user_extra_grant_batches", Column: "kind",
		DDL: "varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT 'gift' " +
			"COMMENT 'gift=赠送(限速不提升) paid=付费(限速按包内档位)'",
		Why: "赠送包与付费包在限速上口径不同；没有这一列只能二选一：" +
			"要么所有包都提升限速（等于白送提速），要么都不提升（付费用户被限速）",
	},
}

func init() {
	schemaMigrationsCore = append(schemaMigrationsCore, schemaMigrationsGrantKind...)
}
