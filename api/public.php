<?php
/**
 * 公开 API（首页等无需登录的页面使用）
 * route=sources  — 返回所有已启用的上游源及模型列表
 */
declare(strict_types=1);

require_once __DIR__ . '/../common/bootstrap.php';

/** 输出 JSON 并结束 */
function pub_ok(mixed $data = []): never
{
    header('Content-Type: application/json; charset=utf-8');
    echo json_encode(['ok' => true, 'data' => $data], JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES);
    exit;
}

$route = (string)($_GET['route'] ?? '');

// ---------- 获取 mihomo 测速一次性令牌（10s 有效，只能用一次） ----------
if ($route === 'get_delay_token') {
    if (!redis()) {
        http_response_code(500);
        header('Content-Type: application/json');
        echo json_encode(['error' => 'Redis 不可用']);
        exit;
    }

    // IP 频率限制：每 IP 每分钟最多 20 个令牌（足够一次性测完 20 个节点）
    // 真实客户端 IP（支持 CDN 透传，见 common/client-ip.php）
    $ip = function_exists('client_ip') ? client_ip() : (string)($_SERVER['REMOTE_ADDR'] ?? 'unknown');
    $rateKey = 'delay_token_rate_' . $ip;
    $count = (int)(redis()->get($rateKey) ?: 0);
    if ($count >= 20) {
        http_response_code(429);
        header('Content-Type: application/json');
        echo json_encode(['error' => '请求过于频繁，请 1 分钟后再试']);
        exit;
    }
    redis()->incr($rateKey);
    redis()->expire($rateKey, 60);

    // 生成高强度一次性令牌：16 字节真随机数（128 位熵，暴力破解需 2^128 次尝试）
    $token = bin2hex(random_bytes(16));

    $key = 'delay_token_' . $token;
    redis()->setex($key, 10, 'unused'); // 10s TTL，标记未使用

    header('Content-Type: application/json');
    echo json_encode(['ok' => true, 'token' => $token]);
    exit;
}

if ($route === 'sources') {
    $rows = db()->query(
        'SELECT id, name, tier, models, vision_models, status FROM api_sources WHERE status = 1 AND user_id IS NULL ORDER BY priority ASC, id ASC'
    )->fetchAll();
    foreach ($rows as &$r) {
        $r['models'] = json_decode($r['models'] ?? '[]', true) ?: [];
        $r['vision_models'] = json_decode($r['vision_models'] ?? '[]', true) ?: [];
    }
    unset($r);
    pub_ok(['sources' => $rows]);
} else {
    http_response_code(404);
    echo json_encode(['error' => 'unknown route']);
}