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
}
