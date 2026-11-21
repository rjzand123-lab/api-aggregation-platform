<?php
/**
 * 认证会话辅助：HTTPS 判定、安全启动/释放会话、会话空闲超时、后台入口 admin_begin
 * 由 common/auth.php 加载；管理员/用户端会话名常量定义在 auth.php。
 */
declare(strict_types=1);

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
