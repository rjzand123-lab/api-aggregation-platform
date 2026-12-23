// 模型元数据厂商列表列：model_meta.providers_json 存模型可用厂商（如 antdigital/deepseek）。
package app

var schemaMigrationModelMetaProviders = []schemaColumn{
	{
		Table: "model_meta", Column: "providers_json",
		DDL: "text COLLATE utf8mb4_unicode_ci COMMENT '模型可用厂商JSON数组（支付宝等）'",
		Why: "编辑弹窗重开时按模型渲染厂商复选框，不要求重新获取模型列表",
	},
}

func init() {
	schemaMigrationsCore = append(schemaMigrationsCore, schemaMigrationModelMetaProviders...)
}
