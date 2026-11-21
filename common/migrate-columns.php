<?php
/**
 * 数据库迁移步骤 9-15、23-28、34：列新增与源级冷却
 * 由 common/migrate.php 的 migrate_db() 调度；幂等，可重复执行。
 * 所有表名/列名均为代码内固定常量，参数化调用，无外部输入。
 */
declare(strict_types=1);

/** 步骤9-15：单列新增（vision_models / consecutive_fail / source_key_note / request_body / upstream_error / ds_opt / use_proxy） */
function migrate_columns(): void
{
    // 9. 多模态模型标记：api_sources.vision_models（JSON数组）
    if (!db_has_column('api_sources', 'vision_models')) {
        db()->prepare("ALTER TABLE api_sources ADD COLUMN vision_models TEXT NULL COMMENT '多模态(图片)模型列表，JSON数组' AFTER models")->execute();
    }
    // 10. source_keys.consecutive_fail（连续失败计数器，用于智能跳过失效 Key）
    if (!db_has_column('source_keys', 'consecutive_fail')) {
        db()->prepare("ALTER TABLE source_keys ADD COLUMN consecutive_fail INT NOT NULL DEFAULT 0 COMMENT '连续失败次数，成功一次清零' AFTER fail_count")->execute();
    }
    // 11. request_logs.source_key_note（实际使用的上游密钥备注名快照）
    if (!db_has_column('request_logs', 'source_key_note')) {
        db()->prepare("ALTER TABLE request_logs ADD COLUMN source_key_note VARCHAR(100) NOT NULL DEFAULT '' COMMENT '实际使用的上游密钥备注' AFTER source_key_id")->execute();
    }
    // 12. request_logs.request_body（完整请求 JSON，调试用）
    if (!db_has_column('request_logs', 'request_body')) {
        db()->prepare("ALTER TABLE request_logs ADD COLUMN request_body MEDIUMTEXT NULL COMMENT '请求体完整JSON（调试用）' AFTER cached_tokens")->execute();
    }
    // 13. request_logs.upstream_error（上游返回的原始错误体，调试 4xx/5xx 用）
    if (!db_has_column('request_logs', 'upstream_error')) {
        db()->prepare("ALTER TABLE request_logs ADD COLUMN upstream_error MEDIUMTEXT NULL COMMENT '上游返回的原始错误体(JSON/文本)' AFTER request_body")->execute();
    }
    // 14. client_keys.ds_opt（密钥级 DeepSeek 优化开关）
    if (!db_has_column('client_keys', 'ds_opt')) {
        db()->prepare("ALTER TABLE client_keys ADD COLUMN ds_opt TINYINT NOT NULL DEFAULT 0 COMMENT 'DeepSeek优化开关:0=关 1=开' AFTER key_type")->execute();
    }
    // 15. api_sources.use_proxy（源级代理开关）
    if (!db_has_column('api_sources', 'use_proxy')) {
        db()->prepare("ALTER TABLE api_sources ADD COLUMN use_proxy TINYINT NOT NULL DEFAULT 0 COMMENT '走代理开关:0=直连 1=经代理转发' AFTER extra_headers")->execute();
    }
    // 23. client_keys.rep_detect（密钥级复读熔断开关：检测到模型复读死循环时强制截断输出）
    if (!db_has_column('client_keys', 'rep_detect')) {
        db()->prepare("ALTER TABLE client_keys ADD COLUMN rep_detect TINYINT NOT NULL DEFAULT 0 COMMENT '复读熔断开关:0=关 1=开（检测到模型复读死循环时强制截断输出）' AFTER ds_opt")->execute();
    }
    // 24-26. request_logs 三时间点（毫秒级）：接收 → 发送上游 → 上游返回。
    // 用于区分「项目前段开销」与「上游耗时」，定位卡顿环节；历史数据这三列为 NULL。
    if (!db_has_column('request_logs', 'recv_at')) {
        db()->prepare("ALTER TABLE request_logs ADD COLUMN recv_at DATETIME(3) NULL COMMENT '网站接收请求时间（毫秒级）' AFTER requested_at")->execute();
    }
    if (!db_has_column('request_logs', 'sent_at')) {
        db()->prepare("ALTER TABLE request_logs ADD COLUMN sent_at DATETIME(3) NULL COMMENT '发送上游请求时间（毫秒级）' AFTER recv_at")->execute();
    }
    if (!db_has_column('request_logs', 'resp_at')) {
        db()->prepare("ALTER TABLE request_logs ADD COLUMN resp_at DATETIME(3) NULL COMMENT '上游返回完成时间（毫秒级）' AFTER sent_at")->execute();
    }
    // 27. request_logs.ttft_ms（首字节延迟）：-1 表示非流式或未捕获，0 表示立即返回。
    // 流式的 response_ms 是整段流时长，无法反映「首字慢」；TTFT 才是体感卡顿的直接指标。
    if (!db_has_column('request_logs', 'ttft_ms')) {
        db()->prepare("ALTER TABLE request_logs ADD COLUMN ttft_ms INT NOT NULL DEFAULT -1 COMMENT '首字节延迟TTFT(毫秒)；-1=非流式/未捕获' AFTER response_ms")->execute();
    }
    // 28. api_sources.rate_limit_codes（源级限流状态码自定义）：空=默认仅 429。
    // 部分上游用 503/529 等表示过载限流，需要按源区分，否则这些源不会被挂起重试。
    if (!db_has_column('api_sources', 'rate_limit_codes')) {
        db()->prepare("ALTER TABLE api_sources ADD COLUMN rate_limit_codes VARCHAR(64) NOT NULL DEFAULT '' COMMENT '限流HTTP状态码，逗号分隔（如429,503）；空=默认仅429' AFTER use_proxy")->execute();
    }
    // 29. api_sources.context_budget_chars（发上游前的消息字符预算）：0=不裁剪。
    // Trae 类反代单次请求有窗口上限（实测约 2.3 万字符可过、2.5 万起 4026），
    // agent 工具输出一多就会顶爆；提前裁剪避免整条请求失败（见 common/trae-trim.php）。
    if (!db_has_column('api_sources', 'context_budget_chars')) {
        db()->prepare("ALTER TABLE api_sources ADD COLUMN context_budget_chars INT NOT NULL DEFAULT 18000 COMMENT '发上游前消息字符预算（0=不裁剪）' AFTER rate_limit_codes")->execute();
    }
    // 30. model_meta.effort_json（模型的思考档位声明）：JSON，含 options/by_function/default。
    // 来源优先级：IDE 快照导入（Trae state.vscdb/models.json）> 手工填写；为空则回退静态映射。
    // 上游服务端没有档位接口，只能靠快照解析或人工录入（见 common/trae-effort.php）。
    if (!db_has_column('model_meta', 'effort_json')) {
        db()->prepare("ALTER TABLE model_meta ADD COLUMN effort_json TEXT NULL COMMENT '思考档位声明JSON（options/by_function/default）；空=回退静态映射' AFTER multiplier")->execute();
    }
    // 31. api_sources.thinking_mode（是否给该上游注入 thinking 参数）：0=自动 / 1=总是 / 2=从不。
    // 背景：网关的「DeepSeek 优化」会对名字以 deepseek 开头的模型无条件注入
    // thinking={"type":"enabled"}，这是 Anthropic 风格字段；AMD 这类严格校验的
    // OpenAI 兼容网关会直接 400 unsupported_parameter（要 reasoning_effort）。
    // 所以按上游给开关：自动=沿用旧规则（deepseek 名才注入），从不=绝不发 thinking。
    if (!db_has_column('api_sources', 'thinking_mode')) {
        db()->prepare("ALTER TABLE api_sources ADD COLUMN thinking_mode TINYINT NOT NULL DEFAULT 0 COMMENT 'thinking参数注入：0自动(deepseek名) 1总是 2从不' AFTER context_budget_chars")->execute();
    }
    // 32. model_meta.thinking_mode（模型级覆盖）：0=跟随源，1=注入，2=不注入。
    if (!db_has_column('model_meta', 'thinking_mode')) {
        db()->prepare("ALTER TABLE model_meta ADD COLUMN thinking_mode TINYINT NOT NULL DEFAULT 0 COMMENT 'thinking注入覆盖：0跟随源 1注入 2不注入' AFTER effort_json")->execute();
    }
}

/**
 * 步骤 34：源级冷却（带恢复时刻）。
 * cooldown_until = 下次可用时间点（NULL=正常）；cooldown_reason = 最近一次冷却原因。
 * 由 common/source-cooldown.php 读写，proxy-failover.php 在源彻底失败后标记、成功时清除。
 */
function migrate_source_cooldown(): void
{
    if (!db_has_column('api_sources', 'cooldown_until')) {
        db()->prepare("ALTER TABLE api_sources ADD COLUMN cooldown_until DATETIME NULL COMMENT '源冷却到期时间（NULL=正常可选用）' AFTER rate_limit_codes")->execute();
    }
    if (!db_has_column('api_sources', 'cooldown_reason')) {
        db()->prepare("ALTER TABLE api_sources ADD COLUMN cooldown_reason VARCHAR(120) NOT NULL DEFAULT '' COMMENT '最近一次源冷却原因（限流/凭据失效/上游故障）' AFTER cooldown_until")->execute();
    }
}

/**
 * 步骤 44：费率峰谷价（DeepSeek 官方口径：空闲时段价 = 高峰时段价的一半）。
 * price_rules 三列 *_price_offpeak 为 NULL 时表示该规则不分峰谷（沿用原单价格式），
 * 因此老数据与老规则零改动即可继续工作；填了才启用峰谷切换。
 * 峰谷判定见 common/billing-peak.php，取价逻辑见 billing_price()。
 */
function migrate_billing_peak(): void
{
    foreach ([
        'input_price_offpeak'  => ['input_price',  '空闲时段输入单价 元/每百万token（NULL=不分峰谷）'],
        'output_price_offpeak' => ['output_price', '空闲时段输出单价 元/每百万token（NULL=不分峰谷）'],
        'cached_price_offpeak' => ['cached_price', '空闲时段缓存命中单价 元/每百万token（NULL=不分峰谷）'],
    ] as $col => [$after, $cmt]) {
        if (!db_has_column('price_rules', $col)) {
            db()->prepare("ALTER TABLE price_rules ADD COLUMN {$col} DECIMAL(12,6) NULL COMMENT '{$cmt}' AFTER {$after}")->execute();
        }
    }
}
