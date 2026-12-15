// 请求日志补会话标识列（2026-12-15）：落转发层做粘性用的那个指纹，与绑定键同源。
package app

// schemaMigrationsSessionTrace 请求日志的会话溯源列
//
// 由 init 追加到 schemaMigrationsCore 末尾（与 migrate_loginip.go 同一范式），
// 由 migrate_part3.go 的 RunMigrations 统一执行，幂等（先查 information_schema）。
var schemaMigrationsSessionTrace = []schemaColumn{
	{
		Table: "request_logs", Column: "session_fp",
		DDL: "varchar(32) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '会话指纹（与转发层会话绑定同源，空=未能识别会话）'",
		Why: "日志页要按会话把请求折叠成组；没有这一列就只能按时间窗口近似，跨小时的长对话会被切成多段",
	},
	{
		Table: "request_logs", Column: "session_msg_count",
		DDL: "int(11) NOT NULL DEFAULT '0' COMMENT '会话本次消息条数（识别新对话的依据）'",
		Why: "同一段对话消息数只增不减，新对话从少量消息开始；缺这一列无法解释「为什么同样指纹换了账号」",
	},
}

// schemaIndexesSessionTrace 按会话查日志的索引
//
// 独立成切片：索引在 RunMigrations 里与列分开执行（见 migrate_part3.go），
// 混进列清单会被当成列名去查 information_schema。
var schemaIndexesSessionTrace = []schemaIndex{
	{
		Table: "request_logs", Name: "idx_session",
		SQL: "CREATE INDEX `idx_session` ON `request_logs` (`session_fp`, `created_at`)",
		Why: "按会话折叠与按会话筛选都走这个前缀；无索引时日志页每次翻页都要全表扫",
	},
	{
		Table: "request_logs", Name: "idx_session_id",
		SQL: "CREATE INDEX `idx_session_id` ON `request_logs` (`session_fp`, `id`)",
		Why: "按会话取「最近活跃的 N 个」需要 ORDER BY MAX(id)：带上 id 才能走松散索引扫描，实测 138ms → 16ms",
	},
}

func init() {
	schemaMigrationsCore = append(schemaMigrationsCore, schemaMigrationsSessionTrace...)
	schemaMigrationIndexes = append(schemaMigrationIndexes, schemaIndexesSessionTrace...)
}
