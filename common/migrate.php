<?php
/**
 * 数据库自动迁移（幂等，老库升级用）
 * 探测缺表/缺列则自动补齐，可重复执行、无副作用。
 * 在 admin_begin() 与 v1/index.php 开头调用。
 * 所有表名/列名均为代码内固定常量，参数化调用，无外部输入。
 * 步骤按主题拆分：步骤1-8 在 migrate-steps.php，余额系统在 migrate-billing.php。
 */
declare(strict_types=1);

require_once __DIR__ . '/migrate-steps.php';
require_once __DIR__ . '/migrate-billing.php';
// db_has_column / db_has_table 的真实实现位于 source-cache.php（本文件兜底包装引用的
// \common\router\ 命名空间已不存在）：先加载真实定义，避免包装触发时调用未定义函数
require_once __DIR__ . '/source-cache.php';

// db_has_column 和 db_has_table 已移至 common/router.php 避免重复声明

/** @see \common\router\db_has_column() */
if (!function_exists('db_has_column')) {
    function db_has_column(string $table, string $column): bool
    {
        return \common\router\db_has_column($table, $column);
    }
}

/** @see \common\router\db_has_table() */
if (!function_exists('db_has_table')) {
    function db_has_table(string $table): bool
    {
        return \common\router\db_has_table($table);
    }
}

/** 迁移版本号：新增迁移步骤时 +1，同时确保旧版本标记文件失效（重新执行迁移后自动覆盖） */
define('DB_MIGRATION_VERSION', '35');

/** 执行迁移（重复调用安全）；首次完成后写入版本标记，后续请求直接跳过全部检测 */
function migrate_db(): void
{
    // 版本化标记文件存在且版本一致 → 全部迁移已完成，跳过 information_schema/DDL 检测
    // （这些检测在 v1 接口每次请求都会触发，实测约 50-80ms/请求）
    $flagFile = dirname(__DIR__) . '/install/.migrated';
    if (is_file($flagFile) && trim((string)@file_get_contents($flagFile)) === DB_MIGRATION_VERSION) {
        return;
    }
    migrate_tables();
    migrate_levels();
    migrate_key_security();
    migrate_source_keys();
    migrate_columns();
    migrate_source_cooldown();
    migrate_misc();
    migrate_billing();
    // 全部迁移检查通过 → 写入版本标记，后续请求跳过检测
    @file_put_contents($flagFile, DB_MIGRATION_VERSION);
}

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

/** 步骤16-19：settings 表 / protocol 列 / 赠送余额过期时间 */
function migrate_misc(): void
{
    // 16. settings 表（key-value 配置存储）
    if (!db_has_table('settings')) {
        $sql = "CREATE TABLE IF NOT EXISTS settings (
            skey VARCHAR(64) NOT NULL PRIMARY KEY,
            svalue TEXT NULL,
            updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP
        ) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='全局配置(key-value)'";
        db()->prepare($sql)->execute();
    }
    // 17. api_sources.protocol（上游协议：openai=chat/completions；anthropic=Messages）
    if (!db_has_column('api_sources', 'protocol')) {
        db()->prepare("ALTER TABLE api_sources ADD COLUMN protocol VARCHAR(16) NOT NULL DEFAULT 'openai' COMMENT '上游协议:openai/anthropic' AFTER base_url")->execute();
    }
    // 19. 赠送余额有效期字段（如果尚未添加）
    if (!db_has_column('users', 'granted_expire_at')) {
        db()->prepare("ALTER TABLE users ADD COLUMN granted_expire_at DATETIME NULL COMMENT '赠送余额过期时间，NULL=永不过期' AFTER granted_balance")->execute();
    }
    // 20. user_registrations 表（前台注册审计：谁在何时以何 IP 注册）
    if (!db_has_table('user_registrations')) {
        $sql = "CREATE TABLE IF NOT EXISTS user_registrations (
            id INT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
            user_id INT UNSIGNED NULL COMMENT 'users.id',
            username VARCHAR(50) NOT NULL COMMENT '注册用户名',
            ip VARCHAR(45) NOT NULL DEFAULT '' COMMENT '注册来源IP',
            created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
            INDEX idx_created (created_at)
        ) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='前台注册审计'";
        db()->prepare($sql)->execute();
    }
    // 21. usage_totals 表（全站累计 token，独立于请求日志：清空日志不影响累计；BIGINT 无上限）
    if (!db_has_table('usage_totals')) {
        $sql = "CREATE TABLE IF NOT EXISTS usage_totals (
            id TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '固定单行',
            total_tokens BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '历史累计token（成功请求 输入+输出+缓存命中）',
            updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
            PRIMARY KEY (id)
        ) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='全站累计token（清空日志不影响）'";
        db()->prepare($sql)->execute();
    }
    // 回填初始值：取余额流水(type=consume)的历史 token 累计。
    // request_logs 可能被清空过（历史 token 已丢失），balance_logs 是计费流水、不受日志清空影响，作为完整历史起点。
    $cnt = (int)db()->query('SELECT COUNT(*) FROM usage_totals')->fetchColumn();
    if ($cnt === 0) {
        $hist = (int)db()->query(
            "SELECT COALESCE(SUM(prompt_tokens),0) + COALESCE(SUM(completion_tokens),0) + COALESCE(SUM(cached_tokens),0)
             FROM balance_logs WHERE type = 'consume'"
        )->fetchColumn();
        db()->prepare('INSERT INTO usage_totals (id, total_tokens) VALUES (1, ?)')->execute([$hist]);
    }
    // 22. user_checkins 表（每日签到：user_id+check_date 唯一约束，天然防并发重复签到）
    if (!db_has_table('user_checkins')) {
        $sql = "CREATE TABLE IF NOT EXISTS user_checkins (
            id INT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
            user_id INT UNSIGNED NOT NULL COMMENT 'users.id',
            check_date DATE NOT NULL COMMENT '签到日（本地时区）',
            amount DECIMAL(10,6) NOT NULL DEFAULT 0 COMMENT '签到入账金额(元)',
            created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
            UNIQUE KEY uk_user_date (user_id, check_date)
        ) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='每日签到记录'";
        db()->prepare($sql)->execute();
    }
    // 24. model_meta 表（模型级标签：速度/免费/多模态/编程/聊天，源+模型 唯一）
    if (!db_has_table('model_meta')) {
        $sql = "CREATE TABLE IF NOT EXISTS model_meta (
            id INT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
            source_id INT UNSIGNED NOT NULL COMMENT 'api_sources.id',
            model_id VARCHAR(191) NOT NULL COMMENT '模型ID（源内名称）',
            speed_ms INT NOT NULL DEFAULT 0 COMMENT '实测最快延迟(毫秒)，0=未测',
            is_free TINYINT NOT NULL DEFAULT 0 COMMENT '免费:0=付费 1=免费',
            vision TINYINT NOT NULL DEFAULT 0 COMMENT '多模态(图片):0=否 1=是',
            coding TINYINT NOT NULL DEFAULT 0 COMMENT '编程能力强:0=否 1=是',
            chat TINYINT NOT NULL DEFAULT 1 COMMENT '适合聊天:0=否 1=是',
            speed_at DATETIME NULL COMMENT '最近一次测速时间',
            updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
            UNIQUE KEY uk_source_model (source_id, model_id)
        ) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='模型级标签(速度/免费/能力)，/v1/models 展示与路由排序用'";
        db()->prepare($sql)->execute();
    }
    // 25. model_meta 编程能力参考列：自动标注信号 + 权威基准分数（公开数据，来源可审计）
    if (!db_has_column('model_meta', 'coding_ref')) {
        db()->prepare("ALTER TABLE model_meta ADD COLUMN
            coding_ref VARCHAR(32) NOT NULL DEFAULT '' COMMENT '编程参考分（如 SWE-bench Verified %），公开基准数据' AFTER coding")->execute();
    }
    if (!db_has_column('model_meta', 'coding_ref_note')) {
        db()->prepare("ALTER TABLE model_meta ADD COLUMN
            coding_ref_note VARCHAR(191) NOT NULL DEFAULT '' COMMENT '参考分来源标注（厂商报告/榜单名+日期）' AFTER coding_ref")->execute();
    }
    if (!db_has_column('model_meta', 'coding_ref_at')) {
        db()->prepare("ALTER TABLE model_meta ADD COLUMN
            coding_ref_at DATETIME NULL COMMENT '参考分数据采集/更新时间' AFTER coding_ref_note")->execute();
    }
    // 26. 编程参考分数值化：coding_ref 从分档字符串改 0-100 数值（公开信号打分/人工权威分），
    //     加 coding_manual 人工覆盖标记；client_keys.prefer 密钥用途（chat/coding 排序用）
    $codingRefType = db()->query("SHOW COLUMNS FROM model_meta LIKE 'coding_ref'")->fetch();
    if ($codingRefType && stripos((string)$codingRefType['Type'], 'varchar') !== false) {
        // 旧分档数据转换：S=85 A=70 B=55（旧脚本标的值）；其余（含空串）→ 0，再改列类型
        db()->prepare("UPDATE model_meta SET coding_ref = CASE coding_ref WHEN 'S' THEN 85 WHEN 'A' THEN 70 WHEN 'B' THEN 55 ELSE 0 END")->execute();
        db()->prepare("ALTER TABLE model_meta MODIFY coding_ref SMALLINT NOT NULL DEFAULT 0 COMMENT '编程参考分0-100：公开信号打分或人工权威分，0=未标注'")->execute();
    }
    if (!db_has_column('model_meta', 'coding_manual')) {
        db()->prepare("ALTER TABLE model_meta ADD COLUMN
            coding_manual TINYINT NOT NULL DEFAULT 0 COMMENT '人工覆盖标记:1=人工填写过参考分（脚本不再覆盖）' AFTER coding_ref_at")->execute();
    }
    // 35. 反代积分倍率（源×模型维度）：WorkBuddy/Qoder 目录已解析出 multiplier，
    //     落 model_meta 才能保存后不丢；NULL=上游未提供，数值越低越便宜。
    if (!db_has_column('model_meta', 'multiplier')) {
        db()->prepare("ALTER TABLE model_meta ADD COLUMN
            multiplier DECIMAL(10,4) NULL COMMENT '反代积分倍率（越低越便宜；NULL=上游未提供）' AFTER coding_manual")->execute();
    }
    if (!db_has_column('client_keys', 'prefer')) {
        db()->prepare("ALTER TABLE client_keys ADD COLUMN
            prefer VARCHAR(16) NOT NULL DEFAULT 'chat' COMMENT '密钥用途:chat=聊天(默认排序) coding=编程倾向(模型按参考分降序)' AFTER rep_detect")->execute();
    }
    // 编程勾选阈值设置（settings 表，默认 65）
    $thr = db()->prepare('SELECT svalue FROM settings WHERE skey = ?');
    $thr->execute(['coding_ref_threshold']);
    if (!$thr->fetchColumn()) {
        db()->prepare('INSERT INTO settings (skey, svalue) VALUES (?, ?) ON DUPLICATE KEY UPDATE skey = skey')
           ->execute(['coding_ref_threshold', '65']);
    }
    // 27. 模型命名模式（settings.naming_mode：english/english2/chinese/family，默认 english）
    $nm = db()->prepare('SELECT svalue FROM settings WHERE skey = ?');
    $nm->execute(['naming_mode']);
    if (!$nm->fetchColumn()) {
        db()->prepare('INSERT INTO settings (skey, svalue) VALUES (?, ?) ON DUPLICATE KEY UPDATE skey = skey')
           ->execute(['naming_mode', 'english']);
    }
    // 28. 请求载荷落盘：request_logs.payload_path（载荷文件相对路径，正文存
    //     runtime/logs/payload/ 由 common/payload-store.php 压缩写入；空=老数据或落盘降级，正文在 request_body）
    if (!db_has_column('request_logs', 'payload_path')) {
        db()->prepare("ALTER TABLE request_logs ADD COLUMN
            payload_path VARCHAR(120) NULL COMMENT '载荷文件相对路径（runtime/logs/payload/，空=老数据或落盘降级）' AFTER upstream_error")->execute();
    }
    // 29. WorkBuddy 渠道：source_keys.key_value 扩宽到 TEXT。
    //     普通 API Key 是几十字符，但 WorkBuddy 凭据是
    //     {accessToken,refreshToken,uid,domain,expiresAtMs} 的 JSON（两个 JWT 各 1546 字符），
    //     加密后约 4.3KB，远超原 VARCHAR(500) → 插入直接 1406 Data too long。
    //     一次性 MODIFY，已是 TEXT 时跳过（幂等）。
    $kvType = db()->query("SHOW COLUMNS FROM source_keys LIKE 'key_value'")->fetch();
    if ($kvType && stripos((string)$kvType['Type'], 'text') === false) {
        db()->prepare("ALTER TABLE source_keys MODIFY key_value TEXT NOT NULL COMMENT '上游API密钥/凭据，AES-256-GCM 密文（v2: 前缀）；WorkBuddy 渠道存凭据 JSON'")->execute();
    }
    // 30. 反代权限：users.relay_enabled —— 反代渠道是高价值通道（不会返回垃圾模型），
    //     默认不对任何用户开放；管理员在「用户」页逐个启用后，该用户的建密钥表单
    //     才会出现「反代」类型。普通密钥无法路由到反代源（见 common/source-perms.php）。
    if (!db_has_column('users', 'relay_enabled')) {
        db()->prepare("ALTER TABLE users ADD COLUMN
            relay_enabled TINYINT NOT NULL DEFAULT 0 COMMENT '是否允许创建反代类型密钥（0=否，1=是，管理员逐用户启用）' AFTER level")->execute();
    }
    // 31. 模型目录：model_catalog（全局一等对象，一行一个裸模型名）+ model_aliases（旧对外 ID 兼容层）。
    //     为什么建表：对外模型 ID 目前由 api_sources.models 逐源拼出——同名模型跨源重复、档位前缀
    //     随命名模式（english/english2/chinese/family）变化，模型本身无法单独维护状态/标签/排序。
    //     目录表把「模型」提升为一等对象；别名表让旧 ID（free/xxx、免费/xxx、族前缀/xxx）继续可解析。
    //     capabilities 用 TEXT 存 JSON 而非 JSON 列：宝塔环境 MySQL 版本不确定，TEXT 兼容性更稳。
    if (!db_has_table('model_catalog')) {
        db()->prepare("CREATE TABLE IF NOT EXISTS model_catalog (
  id INT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
  model_name VARCHAR(191) NOT NULL COMMENT '对外模型ID（唯一，不带档位前缀）',
  upstream_name VARCHAR(191) NOT NULL DEFAULT '' COMMENT '默认上游模型名，空=同model_name',
  vendor VARCHAR(64) NOT NULL DEFAULT '',
  context_len INT UNSIGNED NOT NULL DEFAULT 0,
  capabilities TEXT NULL COMMENT 'JSON: {\"vision\":true,...}',
  tags VARCHAR(255) NOT NULL DEFAULT '',
  status TINYINT NOT NULL DEFAULT 1 COMMENT '1=对用户可见 0=隐藏',
  coding_ref SMALLINT NOT NULL DEFAULT 0,
  coding_manual TINYINT NOT NULL DEFAULT 0,
  is_free TINYINT NOT NULL DEFAULT 0,
  sort INT NOT NULL DEFAULT 100,
  created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  UNIQUE KEY uk_model_name (model_name),
  KEY idx_status (status)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='模型目录（全局一等对象）'")->execute();
    }
    if (!db_has_table('model_aliases')) {
        db()->prepare("CREATE TABLE IF NOT EXISTS model_aliases (
  alias VARCHAR(191) NOT NULL PRIMARY KEY COMMENT '旧对外ID，如 free/gpt-4o',
  model_name VARCHAR(191) NOT NULL,
  KEY idx_model (model_name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='模型ID别名（兼容层）'")->execute();
    }
    // 建表后立即回填一次（require 放本步内 + function_exists 保护，避免加载顺序/重复声明问题）。
    // 回填失败只记日志不阻断迁移：目录为空时后台仍能正常用，下次部署/重跑迁移会再尝试。
    require_once __DIR__ . '/model-catalog.php';
    if (function_exists('model_catalog_backfill')) {
        try {
            model_catalog_backfill();
        } catch (\Throwable $e) {
            error_log('migrate 31 模型目录回填失败：' . $e->getMessage());
        }
    }
    // 33. abilities 物化索引（模型×渠道可用索引）：路由选源从「每次线性扫描 api_sources.models JSON」
    //     改为查本表；表可随时从 api_sources 全量重建（abilities_rebuild）。
    //     enabled 暂只按源启用计算，model_catalog.status（模型隐藏）留待后续步骤。
    if (!db_has_table('abilities')) {
        db()->prepare("CREATE TABLE IF NOT EXISTS abilities (
  model_name VARCHAR(191) NOT NULL,
  channel_id INT UNSIGNED NOT NULL,
  enabled TINYINT NOT NULL DEFAULT 1,
  priority INT NOT NULL DEFAULT 100,
  weight INT NOT NULL DEFAULT 0,
  updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (model_name, channel_id),
  KEY idx_lookup (model_name, enabled, priority)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='模型×渠道可用索引（路由用，可从 api_sources 全量重建）'")->execute();
    }
    // 建表后立即回填一次；失败只记日志不阻断迁移，后续管理端写操作会再次触发重建。
    require_once __DIR__ . '/abilities.php';
    if (function_exists('abilities_rebuild')) {
        try {
            abilities_rebuild();
        } catch (\Throwable $e) {
            error_log('migrate 33 abilities 回填失败：' . $e->getMessage());
        }
    }
}