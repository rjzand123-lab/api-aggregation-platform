<?php
/**
 * 用户注册路由（公开）
 * 安全顺序：开关硬门 → 方法 → CSRF → 限流 → 参数解析与校验 → 落库
 * 关闭注册时返回 403，且不消耗限流计数、不解析请求体。
 */
declare(strict_types=1);

require_once __DIR__ . '/../../common/register.php';

if ($route === 'register_status') {
    api_ok(['enabled' => register_enabled() ? 1 : 0]);
}

// ---------- 注册动作 ----------
if (!register_enabled()) {
    api_err('注册已关闭', 403);
}
if ($method !== 'POST') { api_err('仅支持 POST', 405); }
api_session(); // api_csrf() 依赖会话中的 token，必须先启动会话
api_csrf();
if (throttle_locked('register')) {
    api_err('尝试过于频繁，请 15 分钟后再试', 429);
}

$body = api_body();
$username = trim((string)($body['username'] ?? ''));
$password = (string)($body['password'] ?? '');

$err = register_validate_username($username) ?? register_validate_password($password);
if ($err !== null) {
    throttle_fail('register');
    api_err($err);
}
$err = register_create($username, $password);
if ($err !== null) {
    throttle_fail('register');
    api_err($err);
}
throttle_clear('register');
    api_ok(['created' => 1]);