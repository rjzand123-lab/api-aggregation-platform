<?php
/** 管理员认证路由：登录、登出、CSRF */
declare(strict_types=1);

if ($route === 'login') {
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $body = api_body();
    if (throttle_locked('admin')) {
        api_err('尝试过于频繁，请 15 分钟后再试', 429);
    }
    $ok = admin_login((string)($body['username'] ?? ''), (string)($body['password'] ?? ''));
    if (!$ok) {
        throttle_fail('admin');
        api_err('账号或密码错误', 401);
    }
    throttle_clear('admin');
    api_session();
    session_regenerate_id(true);
    $_SESSION['admin_uid'] = 1;
    $_SESSION['admin_name'] = trim((string)($body['username'] ?? '')); // 真实管理员名，供计费流水 operator 使用
    $_SESSION['last_active'] = time();
    api_ok(['admin' => 1]);
}

if ($route === 'csrf') {
    api_ok(['token' => api_csrf_token()]);
}

if ($route === 'logout') {
    $_SESSION = [];
    session_destroy();
    api_ok();
}

if ($route === 'me') {
    api_ok(['admin' => 1, 'name' => '管理端']);
}
