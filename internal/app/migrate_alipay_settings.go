// 支付宝渠道级设置列：api_sources.alipay_json 存默认厂商路由（provider）。
package app

var schemaMigrationAlipaySettings = []schemaColumn{
	{
		Table: "api_sources", Column: "alipay_json",
		DDL: "text COLLATE utf8mb4_unicode_ci COMMENT '支付宝渠道设置JSON（默认provider路由）'",
		Why: "protocol=alipay 的渠道级默认厂商路由，随源保存，不依赖系统设置",
	},
}

func init() {
	schemaMigrationsCore = append(schemaMigrationsCore, schemaMigrationAlipaySettings...)
}
