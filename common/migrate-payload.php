<?php
/**
 * 数据库迁移步骤 28-30：请求载荷路径 / 凭据列扩宽 / 反代权限开关
 * 由 common/migrate.php 的 migrate_misc() 调度；幂等，可重复执行。
 */
declare(strict_types=1);

/** 步骤28-30：payload_path、source_keys.key_value TEXT、users.relay_enabled */
function migrate_payload(): void
{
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
    // 31. 载荷分段正文：request_payload_parts
    //     载荷默认落盘（无大小上限）；只有落盘失败降级写库时才可能用到本表——
    //     单个正文流超过 2MB（MEDIUMTEXT 安全分片）就按 seq 分段存，绝不用截断
    //     （截断会切掉 JSON 尾部的 thinking/temperature 等参数，事后无法判断上游究竟收到什么）。
    if (!db_has_table('request_payload_parts')) {
        db()->prepare("CREATE TABLE IF NOT EXISTS request_payload_parts (
  id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
  log_id INT UNSIGNED NOT NULL COMMENT 'request_logs.id',
  kind VARCHAR(8) NOT NULL COMMENT 'request=请求体 error=上游错误体',
  seq INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '分段序号（从0开始，按序拼接）',
  chunk MEDIUMTEXT NOT NULL COMMENT '该段正文（UTF-8 安全切分，拼回=原文）',
  UNIQUE KEY uk_log_kind_seq (log_id, kind, seq),
  KEY idx_log (log_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='载荷分段正文（落盘失败降级且超单列上限时使用，永不截断）'")->execute();
    }
}
