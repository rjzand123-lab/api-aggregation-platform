<?php
/** 用户 API 源测试路由（探测逻辑见 common/probe-source.php，与转发链路同一套语义） */
declare(strict_types=1);

require_once __DIR__ . '/../../common/probe-source.php';
require_once __DIR__ . '/../../common/model-meta.php';

/** 取本人名下的源记录 + 第一个启用密钥明文（须先保存源才能探测） */
function user_probe_target(array $u, int $id): array
{
    $stmt = db()->prepare('SELECT * FROM api_sources WHERE id = ? AND user_id = ?');
    $stmt->execute([$id, (int)$u['id']]);
    $source = $stmt->fetch();
    if (!$source) { api_err('API源不存在或无权操作', 404); }
    $kstmt = db()->prepare('SELECT key_value FROM source_keys WHERE source_id = ? AND enabled = 1 ORDER BY id ASC LIMIT 1');
    $kstmt->execute([$id]);
    $kv = $kstmt->fetchColumn();
    if (!$kv) { api_err('该源没有启用的密钥'); }
    return [$source, key_decrypt((string)$kv)];
}

if ($route === 'source_fetch_models') {
    $u = api_require_user();
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $body = api_body();
    $id = (int)($body['id'] ?? 0);
    if ($id <= 0) { api_err('ID 无效'); }
    [$source, $key] = user_probe_target($u, $id);
    $r = source_probe_models($source, $key);
    if (!$r['ok']) { api_err($r['error'], 500); }
    api_ok(['models' => $r['models'], 'url' => $r['url']]);
}

if ($route === 'source_speed_test') {
    $u = api_require_user();
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $body = api_body();
    $id = (int)($body['id'] ?? 0);
    if ($id <= 0) { api_err('ID 无效'); }
    [$source, $key] = user_probe_target($u, $id);
    $models = json_decode((string)($source['models'] ?? ''), true);
    if (!is_array($models) || !$models) { api_err('该源未配置模型，无法测速'); }
    $results = [];
    foreach (array_values($models) as $m) {
        $src = $source;
        $src['models'] = json_encode([$m], JSON_UNESCAPED_UNICODE);
        $best = null;
        $errMsg = '';
        for ($i = 0; $i < 2; $i++) {
            $r = source_probe_test($src, $key);
            if ($r['ok']) {
                $best = $best === null ? $r['ms'] : min($best, $r['ms']);
            } elseif ($errMsg === '') {
                $errMsg = $r['error'];
            }
        }
        if ($best !== null) {
            model_meta_update_speed($id, (string)$m, $best);
            $results[] = ['model' => (string)$m, 'ok' => true, 'ms' => $best];
        } else {
            $results[] = ['model' => (string)$m, 'ok' => false, 'error' => $errMsg];
        }
    }
    cache_clear('sources');
    api_ok(['results' => $results]);
}

if ($route === 'source_test' || $route === 'balance') {
    $u = api_require_user();
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $body = api_body();
    $id = (int)($body['id'] ?? 0);
    if ($id <= 0) { api_err('ID 无效'); }
    [$source, $key] = user_probe_target($u, $id);
    $r = source_probe_test($source, $key);
    if (!$r['ok']) { api_err('测试失败：' . $r['error'], 500); }
    if ($route === 'balance') {
        api_ok(['status' => 'ok', 'balance' => $r['usage'], 'message' => '查询成功']);
    }
    api_ok(['status' => 'ok', 'message' => '连接正常', 'model' => $r['model'] ?? '', 'ms' => $r['ms'] ?? 0]);
}
