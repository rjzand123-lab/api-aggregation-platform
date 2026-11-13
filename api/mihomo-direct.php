<?php
/**
 * mihomo API 轻量转发层（供前端直连测速使用）
 * 职责：校验一次性令牌 → 透传请求到本机 mihomo:9091 → 返回结果
 * 执行时间：<10ms，几乎不占 PHP-FPM worker
 *
 * 位置说明：原放在 proxy/mihomo-direct.php，与 mihomo 二进制、订阅配置、CLI 脚本同目录；
 * 为了让 nginx 能整目录封死 proxy/（其中含节点密码与订阅 token），已将唯一对外的
 * 本文件迁到 api/ 下。订阅/启动等运维操作全部走 CLI，不经 Web。
 *
 * 关联：令牌由 api/public.php?route=get_delay_token 签发（Redis，10s 有效，一次性）。
 */
declare(strict_types=1);
require_once dirname(__DIR__) . '/common/bootstrap.php';

// 只允许 GET 请求
if ($_SERVER['REQUEST_METHOD'] !== 'GET') {
    http_response_code(405);
    header('Content-Type: application/json');
    echo json_encode(['error' => 'Method not allowed']);
    exit;
}

// 从查询参数或 Header 获取一次性令牌
$token = $_GET['token'] ?? $_SERVER['HTTP_X_MIHOMO_TOKEN'] ?? '';
if ($token === '' || !redis()) {
    http_response_code(401);
    header('Content-Type: application/json');
    echo json_encode(['error' => 'Missing or invalid token']);
    exit;
}

// 令牌格式白名单：签发端为 bin2hex(random_bytes(16)) = 32 位十六进制，
// 先做格式校验再拼 Redis key，避免任意字符串进入键空间。
if (!is_string($token) || !preg_match('/^[a-f0-9]{32}$/', $token)) {
    http_response_code(403);
    header('Content-Type: application/json');
    echo json_encode(['error' => 'Invalid, expired, or already used token']);
    exit;
}

// 校验令牌：必须存在且状态为 unused（原子操作防重放）
$key = 'delay_token_' . $token;
$status = redis()->get($key);
if ($status !== 'unused') {
    http_response_code(403);
    header('Content-Type: application/json');
    echo json_encode(['error' => 'Invalid, expired, or already used token']);
    exit;
}
// 原子标记为已使用（防止并发重用）
redis()->setex($key, 10, 'used');

// 提取路径：/proxies/{node}/delay?timeout=...&url=...
// 白名单：只允许「/proxies/…」且不得含 ..，防止借转发层探测 mihomo 其他管理接口。
$path = (string)($_GET['path'] ?? '');
if ($path === '' || !str_starts_with($path, '/proxies/') || str_contains($path, '..')) {
    http_response_code(400);
    header('Content-Type: application/json');
    echo json_encode(['error' => 'Invalid path']);
    exit;
}

// 构建 mihomo API URL
$mihomoBase = rtrim(getenv('MIHOMO_BASE') ?: 'http://127.0.0.1:9091', '/');
$mihomoSecret = getenv('MIHOMO_SECRET') ?: '';
$url = $mihomoBase . $path;

// 透传请求到 mihomo
$ch = curl_init();
curl_setopt_array($ch, [
    CURLOPT_URL            => $url,
    CURLOPT_RETURNTRANSFER => true,
    CURLOPT_TIMEOUT        => 5,
    CURLOPT_CONNECTTIMEOUT => 2,
    CURLOPT_HTTPHEADER     => [
        'Authorization: Bearer ' . $mihomoSecret,
        'Accept: application/json',
    ],
]);

$body = curl_exec($ch);
$httpCode = curl_getinfo($ch, CURLINFO_HTTP_CODE);
curl_close($ch);

// 返回结果
http_response_code($httpCode);
header('Content-Type: application/json');
echo $body ?: json_encode(['error' => 'mihomo request failed']);
exit;
