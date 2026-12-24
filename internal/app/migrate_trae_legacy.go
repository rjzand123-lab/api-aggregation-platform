// Trae 渠道级新旧通道开关列：api_sources.trae_legacy（1=使用旧通道 llm_utils_chat）。
package app

var schemaMigrationTraeLegacy = []schemaColumn{
	{
		Table: "api_sources", Column: "trae_legacy",
		DDL:  "tinyint(4) NOT NULL DEFAULT '0' COMMENT 'Trae 是否使用旧通道 llm_utils_chat：0=新通道 1=旧通道'",
		Why:  "按 Trae 源在添加/编辑弹窗选择新通道（默认）或旧通道",
	},
}

func init() {
	schemaMigrationsCore = append(schemaMigrationsCore, schemaMigrationTraeLegacy...)
}
