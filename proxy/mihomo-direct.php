<?php
/**
 * mihomo API 轻量转发层（供前端直连测速使用）
 * 职责：校验临时 token → 透传请求到 mihomo:9091 → 返回结果
 * 执行时间：<10ms，几乎不占 PHP-FPM worker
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
$path = $_GET['path'] ?? '';
if ($path === '' || !str_starts_with($path, '/proxies/')) {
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
