// 阶段 5 上下文与思考参数中心化的迁移清单（只新增表/列，可回滚）：
// 新表 token_estimators / model_capabilities / raw_requests；request_logs 补 7 个可空诊断列。
// 由 init 追加到既有迁移清单（同 migrate_p4_*），IF NOT EXISTS / ADD COLUMN 幂等。
package app

import (
	"encoding/json"
	"log"
	"strings"
)

// schemaMigrationTables 阶段 5 新增 3 张表
var schemaMigrationP5Tables = []string{
	`CREATE TABLE IF NOT EXISTS ` + "`token_estimators`" + ` (
  ` + "`id`" + ` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  ` + "`estimator_id`" + ` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '估算器标识，如 text/1.0、mm/1.0',
  ` + "`kind`" + ` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT 'text|mm|tool|calibration',
  ` + "`params_json`" + ` text COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '系数/校准参数 JSON',
  ` + "`version`" + ` varchar(32) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '版本号',
  ` + "`status`" + ` tinyint(4) NOT NULL DEFAULT '1' COMMENT '1=启用 0=停用',
  ` + "`created_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (` + "`id`" + `),
  UNIQUE KEY ` + "`uk_est_version`" + ` (` + "`estimator_id`" + `,` + "`version`" + `),
  KEY ` + "`idx_kind_status`" + ` (` + "`kind`" + `,` + "`status`" + `)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='Token 估算器与系数版本'`,

	`CREATE TABLE IF NOT EXISTS ` + "`model_capabilities`" + ` (
  ` + "`id`" + ` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  ` + "`source_id`" + ` int(10) unsigned NOT NULL DEFAULT '0' COMMENT 'api_sources.id；0=全局',
  ` + "`model_id`" + ` varchar(191) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '模型名（源内名）',
  ` + "`max_input_tokens`" + ` int(11) DEFAULT NULL COMMENT '单次输入限制，区别于上下文窗口',
  ` + "`context_window`" + ` int(11) DEFAULT NULL COMMENT '上下文窗口',
  ` + "`max_output_tokens`" + ` int(11) DEFAULT NULL COMMENT '最大输出 token',
  ` + "`thinking_support`" + ` smallint(6) DEFAULT NULL COMMENT '0不支持 1支持 2仅特定协议',
  ` + "`thinking_can_disable`" + ` tinyint(4) DEFAULT NULL COMMENT '能否关闭思考',
  ` + "`thinking_protocol`" + ` varchar(32) COLLATE utf8mb4_unicode_ci DEFAULT NULL COMMENT 'openai_reasoning_effort|anthropic_thinking_budget|gemini_thinking_config|none',
  ` + "`supported_efforts_json`" + ` text COLLATE utf8mb4_unicode_ci COMMENT '支持的思考档位 JSON 数组',
  ` + "`cap_version`" + ` int(11) NOT NULL DEFAULT '1' COMMENT '能力版本',
  ` + "`updated_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  ` + "`created_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (` + "`id`" + `),
  UNIQUE KEY ` + "`uk_source_model`" + ` (` + "`source_id`" + `,` + "`model_id`" + `)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='模型上下文/思考能力（按源+模型）'`,

	`CREATE TABLE IF NOT EXISTS ` + "`raw_requests`" + ` (
  ` + "`id`" + ` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  ` + "`request_id`" + ` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '统一 Request ID',
  ` + "`body_json`" + ` mediumtext COLLATE utf8mb4_unicode_ci COMMENT '脱敏后的请求原文（默认不存提示词正文）',
  ` + "`prompt_redacted`" + ` tinyint(4) NOT NULL DEFAULT '0' COMMENT '1=提示词正文已替换占位',
  ` + "`created_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  ` + "`expires_at`" + ` datetime DEFAULT NULL COMMENT '保留期到期时间',
  PRIMARY KEY (` + "`id`" + `),
  UNIQUE KEY ` + "`uk_request_id`" + ` (` + "`request_id`" + `),
  KEY ` + "`idx_expires`" + ` (` + "`expires_at`" + `)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='请求原文保留（默认关闭，脱敏，按保留期清理）'`,
}

// schemaMigrationsP5Core 阶段 5 request_logs 补列
var schemaMigrationsP5Core = []schemaColumn{
	{
		Table: "request_logs", Column: "est_prompt_tokens",
		DDL: "int(11) DEFAULT NULL COMMENT '估算 prompt token（与真实 prompt_tokens 分开）'",
		Why: "记录估算值，供与真实 Usage 对比误差",
	},
	{
		Table: "request_logs", Column: "est_completion_tokens",
		DDL: "int(11) DEFAULT NULL COMMENT '估算 completion token'",
		Why: "记录估算输出 token",
	},
	{
		Table: "request_logs", Column: "est_estimator_id",
		DDL: "varchar(64) COLLATE utf8mb4_unicode_ci DEFAULT NULL COMMENT '估算器标识与版本'",
		Why: "估算值可追溯到估算器版本",
	},
	{
		Table: "request_logs", Column: "thinking_spec_json",
		DDL: "text COLLATE utf8mb4_unicode_ci COMMENT '思考参数请求与最终下发摘要（脱敏，不含正文）'",
		Why: "诊断思考参数解析与降级",
	},
	{
		Table: "request_logs", Column: "thinking_downgrade",
		DDL: "varchar(64) COLLATE utf8mb4_unicode_ci DEFAULT NULL COMMENT '思考降级码'",
		Why: "记录 effort_clamped/thinking_unsupported/budget_clamped 等",
	},
	{
		Table: "request_logs", Column: "context_trim_json",
		DDL: "text COLLATE utf8mb4_unicode_ci COMMENT 'TrimInfo 摘要（裁剪发生才写）'",
		Why: "裁剪可追溯、可审计",
	},
	{
		Table: "request_logs", Column: "context_budget_json",
		DDL: "text COLLATE utf8mb4_unicode_ci COMMENT '上下文预算分解摘要'",
		Why: "窗口/输入/输出/思考/余量/最终预算可诊断",
	},
}

func init() {
	schemaMigrationTables = append(schemaMigrationTables, schemaMigrationP5Tables...)
	schemaMigrationsCore = append(schemaMigrationsCore, schemaMigrationsP5Core...)
}

// p5BackfillMarkKey settings 键：阶段 5 回填是否已完成（幂等标记）
const p5BackfillMarkKey = "p5_backfill_v1"

// MigrateContextCenterBackfill 阶段 5 数据回填：默认估算器系数与模型能力。
//
// 幂等（settings 标记 p5_backfill_v1）；缺表/DB 不可用时安全跳过，不写完成标记，
// 下次启动重试。只补充默认值，不覆盖已有配置。
func (a *App) MigrateContextCenterBackfill() {
	if a == nil || a.DB == nil {
		return
	}
	if a.SettingGet(p5BackfillMarkKey, "") == "1" {
		return
	}
	ok := true
	if !a.seedTokenEstimators() {
		ok = false
	}
	if !a.backfillModelCapabilities() {
		ok = false
	}
	if ok {
		if err := a.SettingPut(p5BackfillMarkKey, "1"); err != nil {
			log.Printf("migrate: 写阶段 5 回填标记失败（下次启动重试）: %v", err)
		}
	}
}

// seedTokenEstimators 预置默认估算器与系数版本（INSERT IGNORE 幂等）
func (a *App) seedTokenEstimators() bool {
	if !a.tableExists("token_estimators") {
		log.Printf("migrate: 预置估算器跳过（token_estimators 表不存在）")
		return false
	}
	rows := []struct {
		id, kind, params, version string
	}{
		{"text/1.0", "text", `{"cjk_per_char":0.6,"non_cjk_per_char":0.25}`, "1.0"},
		{"mm/1.0", "mm", `{"image_tokens":1000,"audio_tokens_per_sec":32,"file_tokens_per_page":1000}`, "1.0"},
		{"tool/1.0", "tool", `{"chars_per_token":4}`, "1.0"},
		{"calibration/1.0", "calibration", `{"model_ratios":{}}`, "1.0"},
	}
	for _, r := range rows {
		if _, _, err := a.DB.Exec(
			`INSERT IGNORE INTO token_estimators (estimator_id, kind, params_json, version, status)
			 VALUES (?, ?, ?, ?, 1)`, r.id, r.kind, r.params, r.version); err != nil {
			log.Printf("migrate: 预置估算器 %s 失败（下次启动重试）: %v", r.id, err)
			return false
		}
	}
	return true
}

// backfillModelCapabilities 从 model_meta 推导写入 model_capabilities（仅在空时填）。
//
// 依赖阶段 2/3 已有的 model_meta；缺列/缺表只跳过。
func (a *App) backfillModelCapabilities() bool {
	if !a.tableExists("model_capabilities") {
		log.Printf("migrate: 回填模型能力跳过（model_capabilities 表不存在）")
		return false
	}
	if !a.tableExists("model_meta") {
		log.Printf("migrate: 回填模型能力跳过（model_meta 表不存在）")
		return true
	}
	rows, err := a.DB.Query(
		`SELECT source_id, model_id, context_window, max_output_tokens, effort_json
		   FROM model_meta ORDER BY id ASC`)
	if err != nil {
		log.Printf("migrate: 读取 model_meta 失败（下次启动重试）: %v", err)
		return false
	}
	for _, row := range rows {
		sid := intOf(row, "source_id")
		mid := strings.TrimSpace(strOf(row, "model_id"))
		if sid <= 0 || mid == "" {
			continue
		}
		var window, maxOut any
		if v := intOf(row, "context_window"); v > 0 {
			window = v
		}
		if v := intOf(row, "max_output_tokens"); v > 0 {
			maxOut = v
		}
		support, canDisable, protocol, efforts := deriveThinkingCapsFromEffortJSON(strOf(row, "effort_json"))
		var effortsJSON any
		if len(efforts) > 0 {
			if b, err := json.Marshal(efforts); err == nil {
				effortsJSON = string(b)
			}
		}
		if _, _, err := a.DB.Exec(
			`INSERT INTO model_capabilities
			  (source_id, model_id, context_window, max_output_tokens, thinking_support,
			   thinking_can_disable, thinking_protocol, supported_efforts_json)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			 ON DUPLICATE KEY UPDATE
			  context_window = COALESCE(model_capabilities.context_window, VALUES(context_window)),
			  max_output_tokens = COALESCE(model_capabilities.max_output_tokens, VALUES(max_output_tokens)),
			  thinking_support = COALESCE(model_capabilities.thinking_support, VALUES(thinking_support)),
			  thinking_can_disable = COALESCE(model_capabilities.thinking_can_disable, VALUES(thinking_can_disable)),
			  thinking_protocol = COALESCE(model_capabilities.thinking_protocol, VALUES(thinking_protocol)),
			  supported_efforts_json = COALESCE(model_capabilities.supported_efforts_json, VALUES(supported_efforts_json))`,
			sid, mid, window, maxOut, support, canDisable, protocol, effortsJSON); err != nil {
			log.Printf("migrate: 回填模型能力 %d/%s 失败（下次启动重试）: %v", sid, mid, err)
			return false
		}
	}
	return true
}

// deriveThinkingCapsFromEffortJSON 从 model_meta.effort_json 推导思考能力列
func deriveThinkingCapsFromEffortJSON(raw string) (support, canDisable any, protocol string, efforts []string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil, "", nil
	}
	var d effortJSONShape
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		return nil, nil, "", nil
	}
	if d.Unsupported {
		support = 0
	} else {
		support = 1
	}
	if d.CanDisable != nil {
		if *d.CanDisable {
			canDisable = 1
		} else {
			canDisable = 0
		}
	}
	native := append([]any{}, d.Options...)
	for _, cfg := range d.ByFunction {
		if cfg.SupportThinking && cfg.Options != nil {
			native = append(native, cfg.Options...)
		}
	}
	seen := map[string]bool{}
	for _, n := range native {
		s, ok := n.(string)
		if !ok {
			continue
		}
		if c, ok := effortCanonical(s); ok && !seen[c] {
			seen[c] = true
			efforts = append(efforts, c)
		}
	}
	return support, canDisable, "", efforts
}
