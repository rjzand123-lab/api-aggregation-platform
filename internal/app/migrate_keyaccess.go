// 阶段 7 T7.4：client_keys 访问控制 6 列（幂等增量迁移）。
// 列：ip_whitelist / ip_blacklist / allowed_models / allowed_sources /
// max_concurrent / tpm_limit（DDL 见 docs/plan/phases/p7-security.md §3.2）。
// 挂载同 migrate_keyprefs.go：init() 追加进 schemaMigrationsCore，逐条
// columnExists 后 ADD COLUMN；全部列 NOT NULL DEFAULT，存量行为不变。
package app

// schemaMigrationKeyAccessCols 阶段 7 密钥访问控制补列
//
// 全部列都带 NOT NULL DEFAULT（文本列空串、整数 0）：存量 Key 升级后
// 无需回填，默认即「不限」，行为与升级前完全一致（验收标准 3 的兼容要求）。
var schemaMigrationKeyAccessCols = []schemaColumn{
	{
		Table: "client_keys", Column: "ip_whitelist",
		DDL: "text COMMENT 'IP 白名单，逗号/换行分隔，支持 IPv4/IPv6/CIDR；空=不限'",
		Why: "T7.5：允许调用该密钥的客户端 IP 范围，空=不限（默认行为不变）",
	},
	{
		Table: "client_keys", Column: "ip_blacklist",
		DDL: "text COMMENT 'IP 黑名单，逗号/换行分隔，支持 CIDR；优先级高于白名单'",
		Why: "T7.5：显式拒绝的客户端 IP，先于白名单判定",
	},
	{
		Table: "client_keys", Column: "allowed_models",
		DDL: "text COMMENT '允许模型列表（JSON数组或逗号/换行分隔）；空=按 key_tiers'",
		Why: "T7.6：密钥级模型白名单；空则回退既有 key_tiers 档位语义",
	},
	{
		Table: "client_keys", Column: "allowed_sources",
		DDL: "text COMMENT '允许源/供应商 ID 列表（逗号分隔）；空=不限'",
		Why: "T7.6：密钥级源权限，避免越权使用特定供应商渠道",
	},
	{
		Table: "client_keys", Column: "max_concurrent",
		DDL: "int(11) NOT NULL DEFAULT '0' COMMENT '并发上限，0=不限'",
		Why: "T7.7：进程内并发计数（concurrency.go）的上限来源，0=不限",
	},
	{
		Table: "client_keys", Column: "tpm_limit",
		DDL: "int(11) NOT NULL DEFAULT '0' COMMENT '每分钟 token 上限，0=不限'",
		Why: "T7.8：分钟窗口 token 计数（tpm.go）的上限来源，0=不限",
	},
}

func init() {
	schemaMigrationsCore = append(schemaMigrationsCore, schemaMigrationKeyAccessCols...)
}
