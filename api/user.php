<?php
/**
 * 用户端 API（需用户登录）
 * 路由分发器：将请求分发到对应的路由处理文件
 */
declare(strict_types=1);
require_once __DIR__ . '/_init.php';

// 用户端会话独立于管理员会话（见 common/auth.php 常量），必须在任何 session_start 前设置
session_name(USER_SESSION_NAME);

$route = (string)($_GET['route'] ?? '');
$method = $_SERVER['REQUEST_METHOD'] ?? 'GET';

// ---------- 公开路由（无需认证） ----------
if ($route === 'login') {
    require __DIR__ . '/user-routes/auth.php';
    exit;
}

if (in_array($route, ['register', 'register_status'], true)) {
    require __DIR__ . '/user-routes/register.php';
    exit;
}

// ---------- 以下全部需要用户会话 ----------
switch ($route) {
    case 'logout':
    case 'csrf':
        require __DIR__ . '/user-routes/auth.php';
        break;

    case 'me':
    case 'tokens':
    case 'overview':
        require __DIR__ . '/user-routes/profile.php';
        break;

    case 'keys':
    case 'key_create':
    case 'key_toggle':
    case 'key_ds_toggle':
    case 'key_rep_toggle':
    case 'key_prefer_toggle':
    case 'key_tiers_update':
    case 'key_delete':
        require __DIR__ . '/user-routes/keys.php';
        break;

    case 'models':
    case 'sources':
        require __DIR__ . '/user-routes/source-list.php';
        break;

    case 'source_save':
    case 'source_toggle':
    case 'source_delete':
        require __DIR__ . '/user-routes/source-manage.php';
        break;

    case 'source_fetch_models':
    case 'source_test':
    case 'source_speed_test':
    case 'balance':
        require __DIR__ . '/user-routes/source-test.php';
        break;

    case 'wallet':
    case 'wallet_day':
    case 'wallet_redeem':
    case 'key_quota':
    case 'checkin_status':
    case 'checkin':
        require __DIR__ . '/user-routes/wallet.php';
        break;

    default:
        api_err('未知接口: ' . $route, 404);
}
