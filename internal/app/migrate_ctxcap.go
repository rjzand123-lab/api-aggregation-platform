// 上下文容量自动学习列：model_meta 记录实测能吃下多少字符（NULL=未学到）。
package app

// schemaMigrationCtxCap 上下文容量学习列
var schemaMigrationCtxCap = []schemaColumn{
	{
		Table: "model_meta", Column: "max_ok_chars",
		DDL: "int(11) DEFAULT NULL COMMENT '已确认成功过的最大输入字符数（上游接住了）；NULL=未学到'",
		Why: "自动学习：至少能吃下这么多字符",
	},
	{
		Table: "model_meta", Column: "min_fail_chars",
		DDL: "int(11) DEFAULT NULL COMMENT '已确认超限的最小输入字符数（上游没接住）；NULL=未遇到过超限'",
		Why: "自动学习：这么多字符接不住",
	},
}

func init() {
	schemaMigrationsCore = append(schemaMigrationsCore, schemaMigrationCtxCap...)
}