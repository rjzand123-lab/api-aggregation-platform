// 会话本地缓存估算的日志列迁移（2026-12-25）。
//
// request_logs.session_cache_source 记录 cached_tokens 的来源：
// 空串 = 上游原始值；gateway_estimate = 网关按同会话上一轮 prompt 估算。
// 缺列时写入侧自动省略，保证发版窗口日志不整条失败。
package app

var schemaMigrationsSessionCache = []schemaColumn{
	{
		Table: "request_logs", Column: "session_cache_source",
		DDL: "varchar(32) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT 'cached_tokens 来源（空=上游原始，gateway_estimate=网关估算）'",
		Why: "区分缓存命中是上游上报还是网关按上一轮 prompt 估算；计费始终按上游原始 usage",
	},
}

func init() {
	schemaMigrationsCore = append(schemaMigrationsCore, schemaMigrationsSessionCache...)
}
