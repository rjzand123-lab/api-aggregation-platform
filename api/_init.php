<?php
/**
 * API 统一网关（前后端分离后端）
 * 职责：JSON 进出、安全会话、CSRF、权限校验（用户/管理员）、统一错误响应
 * 供 api/user.php 与 api/admin.php 使用
 */
declare(strict_types=1);

require_once dirname(__DIR__) . '/common/bootstrap.php';
require_once __DIR__ . '/../common/router.php';
require_once __DIR__ . '/../common/proxy.php';
require_once __DIR__ . '/../common/probe.php';

// 老库自动迁移（幂等）
migrate_db();

/** 输出 JSON 并结束 */
function api_ok(mixed $data = []): never
{
    header('Content-Type: application/json; charset=utf-8');
    echo json_encode(['ok' => true, 'data' => $data], JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES);
    exit;
}

/** 输出错误 JSON 并结束 */
function api_err(string $message, int $code = 400): never
{
    // nginx 全局 fastcgi_intercept_errors on + 站点 error_page 404 /404.html 会把 404 的
    // 响应体整个换成 HTML 错误页，前端拿不到这里的文案；JSON 端点统一降级为 400。
    http_response_code($code === 404 ? 400 : $code);
    header('Content-Type: application/json; charset=utf-8');
    echo json_encode(['ok' => false, 'error' => $message], JSON_UNESCAPED_UNICODE);
    exit;
}

/** 启动安全会话（open_basedir 只允许写 /tmp，与后台一致） */
function api_session(): void
{
    session_start_safe();
    // 会话 Cookie 加固（HttpOnly + SameSite=Lax 防 CSRF）
    if (session_status() === PHP_SESSION_ACTIVE) {
        $p = session_get_cookie_params();
        setcookie(
            session_name(),
            session_id(),
            [
                'expires'  => 0,
                'path'     => $p['path'],
                'secure'   => request_is_https(),
                'httponly' => true,
                'samesite' => 'Lax',
            ]
        );
    }
}

/** 要求用户已登录；失败 401 */
function api_require_user(): array
{
    api_session();
    if (empty($_SESSION['user_uid'])) {
        api_err('未登录', 401);
    }
    $user = user_by_id((int)$_SESSION['user_uid']);
    if ($user === null) {
        unset($_SESSION['user_uid'], $_SESSION['user_name']);
        api_err('账号已失效，请重新登录', 401);
    }
    if (!session_idle_touch()) {
        $_SESSION = [];
        session_destroy();
        api_err('登录已过期，请重新登录', 401);
    }
    csrf_token();       // 放锁前确保 token 已落盘（下方 api_csrf() 只读）
    session_release();  // 本请求后续只读会话，立即放锁，避免慢接口卡住同会话其它请求
    return $user;
}

/**
 * 要求管理员会话；失败 401
 * @param bool $writable 为 true 时保持会话可写（登出需 session_destroy），不放锁
 */
function api_require_admin(bool $writable = false): void
{
    api_session();
    if (empty($_SESSION['admin_uid'])) {
        api_err('未登录或没有后台权限', 401);
    }
    if ($writable) {
        return;
    }
    if (!session_idle_touch()) {
        $_SESSION = [];
        session_destroy();
        api_err('登录已过期，请重新登录', 401);
    }
    csrf_token();       // 放锁前确保 token 已落盘（下方 api_csrf() 只读）
    session_release();  // 本请求后续只读会话，立即放锁，避免慢接口卡住同会话其它请求
}

/** 校验 CSRF token（写操作必须携带 X-CSRF-Token 头）；失败 403 */
function api_csrf(): void
{
    $sent = (string)($_SERVER['HTTP_X_CSRF_TOKEN'] ?? '');
    if ($sent === '' || !hash_equals(csrf_token(), $sent)) {
        api_err('CSRF 校验失败，请刷新页面重试', 403);
    }
}

/** 读取并解析 JSON 请求体 */
function api_body(): array
{
    $body = json_body();
    if ($body === null) {
        api_err('请求体必须是合法的 JSON', 400);
    }
    return $body;
}

/** 返回当前会话的 CSRF token（登录后调用） */
function api_csrf_token(): string
{
    api_session();
    return csrf_token();
}
