// 阶段 3 模型中心与供应商账号体系的新表建表清单（7 张）。
//
// 由 init 追加到 schemaMigrationTables（与 migrate_governance.go 同一范式），
// IF NOT EXISTS 幂等，不新建迁移框架。DDL 依据 docs/plan/phases/p3-model-provider.md §4.2。
// 详细决策记录已移入知识库与提交说明。
package app

// schemaMigrationP3Tables 阶段 3 新增的 7 张表：供应商、模型定义/版本/上游/绑定/快照/价格版本
var schemaMigrationP3Tables = []string{
	`CREATE TABLE IF NOT EXISTS ` + "`providers`" + ` (
  ` + "`id`" + ` int(10) unsigned NOT NULL AUTO_INCREMENT,
  ` + "`code`" + ` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '供应商唯一短码，如 deepseek/openrouter/trae',
  ` + "`name`" + ` varchar(100) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '展示名',
  ` + "`kind`" + ` varchar(32) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '平台类型: official|aggregator|relay',
  ` + "`website`" + ` varchar(255) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '',
  ` + "`status`" + ` tinyint(4) NOT NULL DEFAULT '1' COMMENT '0=停用 1=启用（停用=其下渠道不参与新调度）',
  ` + "`remark`" + ` varchar(255) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '',
  ` + "`created_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  ` + "`updated_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (` + "`id`" + `),
  UNIQUE KEY ` + "`uk_code`" + ` (` + "`code`" + `),
  KEY ` + "`idx_status`" + ` (` + "`status`" + `)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='供应商（提供 AI 服务的平台）'`,

	`CREATE TABLE IF NOT EXISTS ` + "`model_definitions`" + ` (
  ` + "`id`" + ` int(10) unsigned NOT NULL AUTO_INCREMENT,
  ` + "`model_key`" + ` varchar(191) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '能力定义键（公共模型名或上游模型名，由 scope 决定）',
  ` + "`scope`" + ` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT 'public' COMMENT 'public=公共模型能力定义（走 catalog）| upstream=上游能力定义',
  ` + "`capabilities`" + ` text COLLATE utf8mb4_unicode_ci COMMENT '能力 JSON，见 §4.3 能力键表',
  ` + "`params`" + ` text COLLATE utf8mb4_unicode_ci COMMENT '采样参数白名单等扩展 JSON',
  ` + "`source`" + ` varchar(32) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT 'manual' COMMENT 'manual|probe|declared（来源，可追溯）',
  ` + "`created_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  ` + "`updated_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (` + "`id`" + `),
  UNIQUE KEY ` + "`uk_scope_key`" + ` (` + "`scope`" + `,` + "`model_key`" + `)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='模型能力定义（可被多个版本/快照引用）'`,

	`CREATE TABLE IF NOT EXISTS ` + "`model_versions`" + ` (
  ` + "`id`" + ` int(10) unsigned NOT NULL AUTO_INCREMENT,
  ` + "`model_key`" + ` varchar(191) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '所属模型（公共模型名或上游模型名）',
  ` + "`scope`" + ` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT 'upstream' COMMENT 'public|upstream',
  ` + "`version`" + ` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '版本标识（如 2025-01-20 / v4.1 / 上游返回的版本串）',
  ` + "`status`" + ` tinyint(4) NOT NULL DEFAULT '1' COMMENT '1=当前版本 0=历史版本',
  ` + "`capabilities_def_id`" + ` int(10) unsigned DEFAULT NULL COMMENT 'model_definitions.id',
  ` + "`effective_from`" + ` datetime DEFAULT NULL,
  ` + "`effective_to`" + ` datetime DEFAULT NULL,
  ` + "`created_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  ` + "`updated_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (` + "`id`" + `),
  UNIQUE KEY ` + "`uk_key_version`" + ` (` + "`scope`" + `,` + "`model_key`" + `,` + "`version`" + `),
  KEY ` + "`idx_key_status`" + ` (` + "`scope`" + `,` + "`model_key`" + `,` + "`status`" + `)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='模型版本（同模型不同版本能力可不同）'`,

	`CREATE TABLE IF NOT EXISTS ` + "`upstream_models`" + ` (
  ` + "`id`" + ` int(10) unsigned NOT NULL AUTO_INCREMENT,
  ` + "`provider_id`" + ` int(10) unsigned NOT NULL COMMENT 'providers.id',
  ` + "`upstream_name`" + ` varchar(191) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '上游真实模型名（base URL 之下、协议认识的名字）',
  ` + "`channel_id`" + ` int(10) unsigned DEFAULT NULL COMMENT '可选：仅该渠道可用；NULL=该供应商下所有渠道',
  ` + "`display_name`" + ` varchar(191) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '',
  ` + "`status`" + ` tinyint(4) NOT NULL DEFAULT '1',
  ` + "`created_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  ` + "`updated_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (` + "`id`" + `),
  UNIQUE KEY ` + "`uk_provider_channel_name`" + ` (` + "`provider_id`" + `,` + "`channel_id`" + `,` + "`upstream_name`" + `),
  KEY ` + "`idx_provider`" + ` (` + "`provider_id`" + `)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='上游真实模型（供应商维度）'`,

	`CREATE TABLE IF NOT EXISTS ` + "`model_alias_bindings`" + ` (
  ` + "`id`" + ` int(10) unsigned NOT NULL AUTO_INCREMENT,
  ` + "`public_model`" + ` varchar(191) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '对外公共模型名（客户端可见）',
  ` + "`provider_id`" + ` int(10) unsigned DEFAULT NULL COMMENT '范围：供应商（NULL=不限）',
  ` + "`channel_id`" + ` int(10) unsigned DEFAULT NULL COMMENT '范围：渠道（NULL=该供应商所有渠道）',
  ` + "`upstream_model`" + ` varchar(191) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '上游真实模型名（发往上游的 model 字段）',
  ` + "`upstream_model_id`" + ` int(10) unsigned DEFAULT NULL COMMENT 'upstream_models.id（可空，历史数据可先不填）',
  ` + "`priority`" + ` int(11) NOT NULL DEFAULT '100' COMMENT '同公共模型下的绑定优先级',
  ` + "`status`" + ` tinyint(4) NOT NULL DEFAULT '1' COMMENT '1=启用 0=停用（停用=不再用于解析）',
  ` + "`migrated_from`" + ` varchar(32) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '来源标记: source_models|source_aliases|source_model_map|manual',
  ` + "`created_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  ` + "`updated_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (` + "`id`" + `),
  UNIQUE KEY ` + "`uk_binding`" + ` (` + "`public_model`" + `,` + "`channel_id`" + `,` + "`upstream_model`" + `),
  KEY ` + "`idx_public`" + ` (` + "`public_model`" + `,` + "`status`" + `),
  KEY ` + "`idx_channel`" + ` (` + "`channel_id`" + `)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='模型别名绑定：公共模型名 → 上游真实模型（可多渠道/多供应商）'`,

	`CREATE TABLE IF NOT EXISTS ` + "`model_capability_snapshots`" + ` (
  ` + "`id`" + ` int(10) unsigned NOT NULL AUTO_INCREMENT,
  ` + "`provider_id`" + ` int(10) unsigned DEFAULT NULL,
  ` + "`channel_id`" + ` int(10) unsigned DEFAULT NULL,
  ` + "`upstream_model`" + ` varchar(191) COLLATE utf8mb4_unicode_ci NOT NULL,
  ` + "`version`" + ` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '',
  ` + "`capabilities`" + ` text COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '能力 JSON 快照（完整，不随源变动）',
  ` + "`capability_hash`" + ` char(40) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '能力 JSON 的 sha1，用于去重/变更检测',
  ` + "`captured_from`" + ` varchar(32) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT 'manual' COMMENT 'manual|probe|declared|upstream',
  ` + "`created_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (` + "`id`" + `),
  KEY ` + "`idx_lookup`" + ` (` + "`channel_id`" + `,` + "`upstream_model`" + `,` + "`created_at`" + `),
  KEY ` + "`idx_provider_model`" + ` (` + "`provider_id`" + `,` + "`upstream_model`" + `)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='模型能力快照（请求记录可引用，追溯当时约束）'`,

	`CREATE TABLE IF NOT EXISTS ` + "`model_price_versions`" + ` (
  ` + "`id`" + ` int(10) unsigned NOT NULL AUTO_INCREMENT,
  ` + "`model_key`" + ` varchar(191) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '公共模型名或（scope=upstream 时）上游模型名',
  ` + "`scope`" + ` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT 'public',
  ` + "`price_rule_id`" + ` int(10) unsigned NOT NULL COMMENT 'price_rules.id（现有表）',
  ` + "`version`" + ` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '价格版本标识（如 2026-01-01）',
  ` + "`effective_from`" + ` datetime NOT NULL,
  ` + "`effective_to`" + ` datetime DEFAULT NULL,
  ` + "`created_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (` + "`id`" + `),
  KEY ` + "`idx_model`" + ` (` + "`scope`" + `,` + "`model_key`" + `,` + "`effective_from`" + `),
  KEY ` + "`idx_rule`" + ` (` + "`price_rule_id`" + `)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='模型与价格版本关联（阶段 6 计费按此取价）'`,
}

func init() {
	schemaMigrationTables = append(schemaMigrationTables, schemaMigrationP3Tables...)
}
