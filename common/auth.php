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
 * 当前请求是否为 HTTPS。
 * 与 bootstrap 传输层加固同一判定：公网走 Cloudflare（Flexible 回源）时源站收到明文 http，
 * 但客户端↔CF 已是 TLS，X-Forwarded-Proto: https 即视为安全连接（否则 CF 下会死循环跳转）。
 */
function request_is_https(): bool
{
    if (!empty($_SERVER['HTTPS'])) {
        return true;
    }
    $viaCf = !empty($_SERVER['HTTP_CF_CONNECTING_IP']) || !empty($_SERVER['HTTP_CF_RAY']);
    return $viaCf && strtolower((string)($_SERVER['HTTP_X_FORWARDED_PROTO'] ?? '')) === 'https';
}

/**
 * 安全启动会话。
 * open_basedir 限制站点只能写 /tmp，而默认 session.save_path 往往在站点外
 * （如 /var/lib/php/sessions），会导致 session_start() 失败。
 * 因此显式把会话文件放到 /tmp（open_basedir 允许的路径）。
 * Cookie 安全属性在 session_start 前统一用 ini 声明（HttpOnly + SameSite=Lax + Secure），
 * 这样 session_regenerate_id() 重发的会话 Cookie 也携带全部属性，不会被 PHP 默认配置覆盖。
 */
function session_start_safe(): void
{
    if (session_status() === PHP_SESSION_ACTIVE) {
        return;
    }
    $dir = sys_get_temp_dir();
    if ($dir !== '' && is_dir($dir) && is_writable($dir)) {
        ini_set('session.save_path', $dir);
    }
    ini_set('session.use_strict_mode', '1');
    ini_set('session.cookie_httponly', '1');
    ini_set('session.cookie_samesite', 'Lax');
    ini_set('session.cookie_secure', request_is_https() ? '1' : '0');
    session_start();
}

/**
 * 释放会话文件锁（$_SESSION 在本请求内仍可读取，但不再写回）。
 * PHP 的 files 会话处理器在 session_start() 期间独占会话文件，同会话的其它请求
 * 会排队到本请求结束——一个慢接口（测速/代理操作/上游探测）就能把该用户所有后台页面卡死。
 * 因此权限校验一结束就应调用本函数。注意：之后 session_destroy() 会失败，
 * 需要销毁会话的路径（登出）必须保持可写、不要释放。
 */
function session_release(): void
{
    if (session_status() === PHP_SESSION_ACTIVE) {
        session_write_close();
    }
}

/** 检查后台会话，未登录跳转后台登录页（相对路径，跟随后台目录名） */
function admin_require(): void
{
    if (empty($_SESSION['admin_uid'])) {
        go_local('login.html');
        exit;
    }
    if (!session_idle_touch()) {
        $_SESSION = [];
        session_destroy();
        go_local('login.html');
        exit;
    }
}

/**
 * 会话空闲超时设置（分钟），存 settings 表 session_idle_timeout；0/空 = 不限制（默认）。
 * 唯一写入口为后台「系统设置」页（admin-routes/settings.php session_set）。
 */
function session_idle_timeout(): int
{
    $v = (int)setting_get('session_idle_timeout', '0');
    return max(0, $v);
}

/**
 * 校验并续期当前会话的空闲时间：超时返回 false（调用方须销毁会话并拒绝），
 * 否则更新时间戳。未启用超时或新会话（无 last_active）直接视为有效并落时间戳。
 */
function session_idle_touch(): bool
{
    $timeout = session_idle_timeout();
    if ($timeout <= 0) {
        return true;
    }
    $now = time();
    $last = (int)($_SESSION['last_active'] ?? 0);
    if ($last > 0 && ($now - $last) > $timeout * 60) {
        return false;
    }
    $_SESSION['last_active'] = $now;
    return true;
}

/** 后台页面统一入口：切管理员会话 + 启动会话 + 校验登录 + 数据库迁移 */
function admin_begin(): void
{
    session_name(ADMIN_SESSION_NAME);
    session_start_safe();
    admin_require();
    migrate_db(); // 老库自动升级（幂等）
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
    return 'thr:' . $action . ':' . ($_SERVER['REMOTE_ADDR'] ?? '');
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
