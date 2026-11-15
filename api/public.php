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
} elseif ($route === 'models') {
    // 公开模型清单（首页用）：按「计费归一后的模型名」聚合，列出哪些渠道提供它。
    // 归一口径复用 common/billing-model-canonical.php（与计费同一套），避免前后端各写一份漂移。
    require_once __DIR__ . '/../common/billing-model-canonical.php';
    $rows = db()->query(
        'SELECT id, name, models FROM api_sources WHERE status = 1 AND user_id IS NULL ORDER BY priority ASC, id ASC'
    )->fetchAll();
    $agg = [];   // 归一模型名 => ['channels'=>[渠道名], 'aliases'=>[原始写法]]
    foreach ($rows as $r) {
        $list = json_decode((string)($r['models'] ?? ''), true);
        if (!is_array($list)) {
            continue;
        }
        foreach ($list as $m) {
            $m = trim((string)$m);
            if ($m === '' || $m === '*') {
                continue;
            }
            $canon = billing_model_canonical($m);
            if (!isset($agg[$canon])) {
                $agg[$canon] = ['channels' => [], 'aliases' => []];
            }
            if (!in_array((string)$r['name'], $agg[$canon]['channels'], true)) {
                $agg[$canon]['channels'][] = (string)$r['name'];
            }
            if ($m !== $canon && !in_array($m, $agg[$canon]['aliases'], true)) {
                $agg[$canon]['aliases'][] = $m;
            }
        }
    }
    $out = [];
    foreach ($agg as $canon => $v) {
        $out[] = [
            'id'       => $canon,
            'channels' => $v['channels'],
            'aliases'  => $v['aliases'],
        ];
    }
    // DeepSeek 排前面，其余按模型名字典序
    usort($out, static function ($a, $b) {
        $ad = stripos($a['id'], 'deepseek') === 0 ? 0 : 1;
        $bd = stripos($b['id'], 'deepseek') === 0 ? 0 : 1;
        return $ad !== $bd ? $ad <=> $bd : strcmp($a['id'], $b['id']);
    });
    pub_ok(['models' => $out]);
} elseif ($route === 'prices') {
    // 公开价目表（首页展示用）：只返回「全站+精确模型」规则，不含源级价与备注等内部信息。
    // 单价单位「元/每百万 token」，与后台费率页一致；缺 *_offpeak 的模型表示该模型不分峰谷。
    $rows = db()->query(
        'SELECT model, input_price, output_price, cached_price,
                input_price_offpeak, output_price_offpeak, cached_price_offpeak
           FROM price_rules
          WHERE enabled = 1 AND source_id IS NULL AND model <> \'*\'
          ORDER BY model ASC'
    )->fetchAll();
    $out = [];
    foreach ($rows as $r) {
        $out[] = [
            'model'   => (string)$r['model'],
            'input'   => (float)$r['input_price'],
            'output'  => (float)$r['output_price'],
            'cached'  => (float)$r['cached_price'],
            // 谷时价：NULL 表示不分峰谷（前端据此显示「空闲同价」或省略）
            'input_offpeak'  => $r['input_price_offpeak'] === null ? null : (float)$r['input_price_offpeak'],
            'output_offpeak' => $r['output_price_offpeak'] === null ? null : (float)$r['output_price_offpeak'],
            'cached_offpeak' => $r['cached_price_offpeak'] === null ? null : (float)$r['cached_price_offpeak'],
        ];
    }
    pub_ok(['prices' => $out, 'unit' => '元/每百万token']);
} else {
    http_response_code(404);
    echo json_encode(['error' => 'unknown route']);
}