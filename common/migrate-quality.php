<?php
/**
 * 数据库迁移步骤 45：模型质量保障（MODEL_QUALITY_GUARD）相关列与默认开关
 *
 * 对应设计：docs/MODEL_QUALITY_GUARD_DESIGN.md 第 12 章「数据库与缓存设计」。
 *   A 组：request_logs 诊断列（模块 A/B/C/D/E 共用，纯增列、全部有默认值）
 *   B 组：model_meta 能力列（上下文窗口 / 输出上限 / 工具三态 / 上下文模式）
 *   C 组：api_sources 上下文列（源级模式覆盖 + 字符/token 校准系数）
 *
 * 两处与文档字面不同、但为满足「默认不改变现有行为」而做的收敛（已在设计文档中标注）：
 *   - api_sources.context_mode 默认 NULL（跟随全局 settings），而不是文档写的 DEFAULT 1：
 *     若默认 1（平衡），则源级覆盖会把全局默认 0（透明）顶掉，上线即开始裁剪，违背第 3 章。
 *   - 追加 protocol_findings / response_state 两列：第 7 章与第 9 章要求「记录校验结果与
 *     五类状态」，但 12.1 的列表里没有载体，故各补一个定长小列。
 *
 * 由 common/migrate.php 的 migrate_db() 调度；幂等，可重复执行。
 * 所有表名/列名均为代码内固定常量，无外部输入。
 */
declare(strict_types=1);

/** 步骤 45：按域依次补齐列与默认开关 */
function migrate_quality(): void
{
    migrate_quality_request_logs();
    migrate_quality_model_meta();
    migrate_quality_sources();
    migrate_quality_settings();
}

/** A 组：request_logs 诊断列（15 列 + 协议校验摘要 + 响应状态） */
function migrate_quality_request_logs(): void
{
    if (!db_has_table('request_logs')) {
        return;
    }
    // 列名 => 列定义。全部可空或带默认值，旧代码写入不受影响（旧代码不写这些列）。
    $cols = [
        'upstream_model'            => "VARCHAR(100) NULL COMMENT '实际上游模型名（model_map 映射后）'",
        'messages_count'            => "INT NOT NULL DEFAULT 0 COMMENT '请求消息条数'",
        'tools_count'               => "INT NOT NULL DEFAULT 0 COMMENT '工具定义个数'",
        'tool_calls_count'          => "INT NOT NULL DEFAULT 0 COMMENT '响应中的工具调用个数'",
        'prompt_chars_sent'         => "INT NOT NULL DEFAULT 0 COMMENT '裁剪后实际发送的消息字符数'",
        'trim_applied'              => "TINYINT NOT NULL DEFAULT 0 COMMENT '本次请求是否发生上下文裁剪'",
        'trimmed_messages_count'    => "INT NOT NULL DEFAULT 0 COMMENT '被裁掉的消息条数'",
        'attempt_count'             => "INT NOT NULL DEFAULT 0 COMMENT '实际打了几次上游'",
        'finish_reason'             => "VARCHAR(32) NULL COMMENT '结束原因（stop/length/tool_calls…）'",
        'protocol_in'               => "VARCHAR(16) NULL COMMENT '客户端协议 chat/responses/anthropic'",
        'protocol_out'              => "VARCHAR(16) NULL COMMENT '实际发往上游的协议/渠道'",
        'model_identity_changed'    => "TINYINT NOT NULL DEFAULT 0 COMMENT '本次是否改变了模型身份'",
        'identity_change_reason'    => "VARCHAR(64) NULL COMMENT '身份改变原因'",
        'parameter_profile'         => "VARCHAR(191) NULL COMMENT '参数档案摘要（think/maxtok/tools…）'",
        'reasoning_content_stripped' => "INT NOT NULL DEFAULT 0 COMMENT '被剥掉 reasoning_content 的消息数'",
        'protocol_findings'         => "VARCHAR(191) NULL COMMENT '协议结构校验摘要（逗号分隔规则名）'",
        'response_state'            => "VARCHAR(32) NULL COMMENT '响应状态：ok/empty_no_content/upstream_error_envelope/parse_failed/client_write_failed/upstream_http_error/transport_error'",
    ];
    foreach ($cols as $col => $ddl) {
        if (!db_has_column('request_logs', $col)) {
            db()->prepare("ALTER TABLE request_logs ADD COLUMN {$col} {$ddl}")->execute();
        }
    }
}

/** B 组：model_meta 模型能力列（三态设计：NULL = 未知，禁止推断） */
function migrate_quality_model_meta(): void
{
    if (!db_has_table('model_meta')) {
        return;
    }
    $cols = [
        'context_window'        => "INT NULL COMMENT '模型上下文窗口(token)，NULL=未知'",
        'max_output_tokens'     => "INT NULL COMMENT '最大输出token，NULL=未知'",
        'supports_tools'        => "TINYINT NULL COMMENT '是否支持工具调用：NULL未知 0否 1是'",
        'supports_parallel_tools' => "TINYINT NULL COMMENT '是否支持并行工具调用：NULL未知 0否 1是'",
        'supports_reasoning'    => "TINYINT NULL COMMENT '是否支持思考参数：NULL未知 0否 1是'",
        'context_mode'          => "TINYINT NULL COMMENT '上下文模式覆盖：NULL跟随源 0透明 1平衡 2保护'",
        'input_budget_tokens'   => "INT NULL COMMENT '覆盖计算出的输入预算(token)'",
    ];
    foreach ($cols as $col => $ddl) {
        if (!db_has_column('model_meta', $col)) {
            db()->prepare("ALTER TABLE model_meta ADD COLUMN {$col} {$ddl}")->execute();
        }
    }
}

/** C 组：api_sources 上下文列（源级模式覆盖 + 字符/token 校准系数） */
function migrate_quality_sources(): void
{
    if (!db_has_table('api_sources')) {
        return;
    }
    // context_mode 默认 NULL = 跟随全局（见文件头说明）
    if (!db_has_column('api_sources', 'context_mode')) {
        db()->prepare("ALTER TABLE api_sources ADD COLUMN context_mode TINYINT NULL COMMENT '上下文模式覆盖：NULL跟随全局 0透明 1平衡 2保护'")->execute();
    }
    if (!db_has_column('api_sources', 'token_chars_ratio')) {
        db()->prepare("ALTER TABLE api_sources ADD COLUMN token_chars_ratio DECIMAL(6,3) NULL COMMENT '字符/token 校准系数（L1 估算用），NULL=按字符构成估算'")->execute();
    }
}

/** 13.1 节新增 settings 键：仅在缺失时写入，不覆盖管理员已改的值 */
function migrate_quality_settings(): void
{
    if (!db_has_table('settings')) {
        return;
    }
    // 键 => [默认值, 说明]；全部与设计文档 13.1 一致，除 context_mode 的 NULL 收敛
    $defaults = [
        'context_guard_mode'       => '0',
        'context_guard_warn_tokens' => '200000',
        'model_identity_guard'     => '0',
        'protocol_validate'        => '0',
        'param_guard'              => '0',
        'response_integrity'       => '0',
        'quality_log_fields'       => '1',
    ];
    $stmt = db()->prepare('INSERT INTO settings (skey, svalue) VALUES (?, ?) ON DUPLICATE KEY UPDATE skey = skey');
    foreach ($defaults as $key => $val) {
        $stmt->execute([$key, $val]);
    }
}