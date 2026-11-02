<?php
/** 用户认证路由 */
declare(strict_types=1);

if ($route === 'login') {
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $body = api_body();
    if (throttle_locked('user')) {
        api_err('尝试过于频繁，请 15 分钟后再试', 429);
    }
    $u = user_login((string)($body['username'] ?? ''), (string)($body['password'] ?? ''));
    if (!$u) {
        throttle_fail('user');
        api_err('用户名或密码错误', 401);
    }
    throttle_clear('user');
    api_session();
    session_regenerate_id(true);
    $_SESSION['user_uid']  = (int)$u['id'];
    $_SESSION['user_name'] = (string)$u['username'];
    $_SESSION['last_active'] = time();
    api_ok(['user' => ['id' => (int)$u['id'], 'username' => $u['username'], 'level' => (int)$u['level']]]);
}

if ($route === 'logout') {
    api_session();
    $_SESSION = [];
    session_destroy();
    api_ok();
}

if ($route === 'csrf') {
    api_ok(['token' => api_csrf_token()]);
}
