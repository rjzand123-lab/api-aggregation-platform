<?php
/**
 * 认证：API 客户端密钥验证 + 后台管理登录会话
 */
declare(strict_types=1);

require_once __DIR__ . '/auth-client-key.php';
require_once __DIR__ . '/auth-cache.php';
require_once __DIR__ . '/settings.php';

// 管理员与用户端使用独立的会话 Cookie（PHP session name 仅允许字母/数字/逗号/短横线），
// 同一浏览器可同时登录两种身份：任何一方的登录（session_regenerate_id 销毁旧文件）或
// 登出都不会影响另一方；CSRF token 也各自独立，身份严格隔离。
define('ADMIN_SESSION_NAME', 'APIGWADMIN');
define('USER_SESSION_NAME', 'APIGWUSER');

require_once __DIR__ . '/auth-session.php';

/**
 * 验证请求中的客户端密钥（Bearer 或 x-api-key），返回带用户信息的记录数组；失败返回 null
 * 返回结构：client_keys 全部字段 + user(users记录|null)
 * user 为 null 表示超级密钥（未绑定用户），全权限
 */
function auth_bearer(): ?array
{
    $key = client_key_candidate();
    if ($key === '') {
        return null;
    }
    $keyHash = 'h:' . hash('sha256', $key);
    $apcuKey = 'auth:' . $keyHash;

    // L1 APCu + L2 Redis 缓存查找（命中含 user 恢复；null 表示未命中或缓存的无效标记）
    $cached = auth_cache_get($keyHash, $apcuKey);
    if ($cached !== null) {
        return $cached;
    }

    // L3: DB 兜底查询
    $stmt = db()->prepare('SELECT * FROM client_keys WHERE key_value = ? LIMIT 1');
    $stmt->execute([$keyHash]);
    $row = $stmt->fetch();
    if (!$row || (int)$row['enabled'] !== 1) {
        auth_cache_negative($apcuKey, redis());
        return null;
    }
    $row = auth_resolve_user($row);
    if ($row === null) {
        return null;
    }
    auth_cache_store($keyHash, $apcuKey, $row, redis());
    return $row;
}

/** 登录后台：校验账号密码（唯一来源 admins 表，config.php 不再参与认证） */
function admin_login(string $user, string $pass): bool
{
    $stmt = db()->prepare('SELECT id, username, pass_hash FROM admins WHERE username = ? AND enabled = 1 LIMIT 1');
    $stmt->execute([$user]);
    $row = $stmt->fetch();
    if (!$row || !hash_equals((string)$row['username'], $user) || !password_verify($pass, (string)$row['pass_hash'])) {
        return false;
    }
    // 懒迁移：登录成功且仍是旧算法（非 $argon2id$ 前缀）→ 用本次明文密码升级为 Argon2id 并写回
    if (strncmp((string)$row['pass_hash'], '$argon2id$', 10) !== 0) {
        db()->prepare('UPDATE admins SET pass_hash = ? WHERE id = ?')
           ->execute([password_hash($pass, PASSWORD_ARGON2ID), (int)$row['id']]);
    }
    return true;
}

/**
 * 登录失败限速（按来源IP，15分钟窗口，基于 rate_counters 表；系统无前台注册）。
 * 窗口内失败 ≥5 次 → 锁 15 分钟；登录成功清除计数。
 */
function throttle_window(): string
{
    return date('YmdHi', (int)(time() - time() % 900));
}

function throttle_ip_key(string $action): string
{
    // 用真实客户端 IP：套 CDN 后 REMOTE_ADDR 是边缘节点，按它限速会误伤所有人（见 common/client-ip.php）
    $ip = function_exists('client_ip') ? client_ip() : (string)($_SERVER['REMOTE_ADDR'] ?? '');
    return 'thr:' . $action . ':' . $ip;
}

/** 当前窗口是否已锁定（失败 ≥5 次） */
function throttle_locked(string $action): bool
{
    $stmt = db()->prepare('SELECT count FROM rate_counters WHERE ckey = ? AND period = ?');
    $stmt->execute([throttle_ip_key($action), throttle_window()]);
    return (int)$stmt->fetchColumn() >= 5;
}

/** 记录一次失败，返回窗口内累计失败次数 */
function throttle_fail(string $action): int
{
    return rate_get(throttle_ip_key($action), throttle_window());
}

/** 成功登录：清除该 IP 的失败计数 */
function throttle_clear(string $action): void
{
    db()->prepare('DELETE FROM rate_counters WHERE ckey = ?')->execute([throttle_ip_key($action)]);
}
