<?php
/**
 * v1 入口路由解析与 CORS 处理
 */
declare(strict_types=1);

// bootstrap 必须最先加载：它负责 display_errors=0 与统一安全响应头。
// 若放在业务库之后（历史顺序即如此），业务库加载失败时 PHP 仍按 php.ini 的
// display_errors=On 把绝对路径与堆栈直接写进响应体（真实信息泄漏，2026-11-02
// 因 workbuddy 文件权限 600 实际发生过），随后 Error 才被 v1/index.php 捕获成 JSON 500。
require_once __DIR__ . '/../common/bootstrap.php';

require_once __DIR__ . '/../common/router.php';
require_once __DIR__ . '/../common/proxy.php';
require_once __DIR__ . '/../common/responses.php';
require_once __DIR__ . '/../common/anthropic.php';
require_once __DIR__ . '/../common/balance-api.php';
require_once __DIR__ . '/../common/users.php';

// 老库自动迁移（幂等）
migrate_db();

/** 输出 CORS 跨域响应头 */
function cors_headers(): void
{
    $cors = [
        'Access-Control-Allow-Origin'  => '*',
        'Access-Control-Allow-Headers' => 'Authorization, Content-Type, x-api-key, anthropic-version',
        'Access-Control-Allow-Methods' => 'POST, GET, OPTIONS',
    ];
    foreach ($cors as $name => $value) {
        header($name . ': ' . $value);
    }
}

// ---------- 路由解析 ----------
$path = $_SERVER['PATH_INFO'] ?? '';
if ($path === '' || $path === '/') {
    $script = $_SERVER['SCRIPT_NAME'] ?? '';
    $base = preg_replace('#/index\.php$#', '', $script);
    $path = str_replace($base, '', $_SERVER['REQUEST_URI'] ?? '');
    // 直接访问入口脚本（/v1/index.php?route=...）时，剥掉脚本名后回退到 ?route= 解析
    $path = str_replace('/index.php', '', $path);
    $path = explode('?', $path)[0] ?? '';
}
if ($path === '' || $path === '/') {
    $path = (string)($_GET['route'] ?? '');
}
$path = '/' . trim($path, '/');
// 地址固定、精确匹配：不做任何前缀拼接/剥离容忍，请求路径是什么就是什么
$route = strtolower($path);

// ---------- CORS ----------
cors_headers();
if (($_SERVER['REQUEST_METHOD'] ?? '') === 'OPTIONS') {
    http_response_code(204);
    exit;
}

// ---------- 客户端协议 ----------
$isAnthropic = ($route === '/messages' || $route === '/messages/count_tokens');
anthropic_client_mode($isAnthropic);

// ---------- 认证 ----------
$client = auth_bearer();
if ($client === null) {
    client_api_error('无效的 API 密钥：请在 Authorization 头使用 Bearer 格式，或在 x-api-key 头中携带密钥', 401, 'invalid_api_key');
}
$keyType = isset($client['key_type']) && $client['key_type'] !== null ? (int)$client['key_type'] : null;
$userId  = isset($client['user_id']) && $client['user_id'] !== null ? (int)$client['user_id'] : null;
// 密钥可调用的公共档位掩码（多选）：旧数据自动从 key_type 推导。
// 写入请求级上下文，source_route_allowed 等十余处调用点无需逐层传参。
$GLOBALS['KEY_TIER_MASK'] = key_tier_mask($client);

return [$route, $client, $keyType, $userId, $isAnthropic];
