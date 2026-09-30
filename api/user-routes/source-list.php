<?php
/** 用户 API 源列表和模型查询路由 */
declare(strict_types=1);

require_once __DIR__ . '/../../common/model-tiers.php';

if ($route === 'models') {
    $u = api_require_user();
    $kid = (int)($_GET['key_id'] ?? 0);
    if ($kid > 0) {
        $stmt = db()->prepare('SELECT * FROM client_keys WHERE id = ? AND user_id = ?');
        $stmt->execute([$kid, (int)$u['id']]);
    } else {
        $stmt = db()->prepare('SELECT * FROM client_keys WHERE user_id = ? AND enabled = 1 ORDER BY id ASC LIMIT 1');
        $stmt->execute([(int)$u['id']]);
    }
    $key = $stmt->fetch();
    if (!$key || (int)$key['enabled'] !== 1) {
        api_err('没有可用的密钥，请先创建并启用密钥', 400);
    }
    $keyType = $key['key_type'] !== null ? (int)$key['key_type'] : null;
    $models = [];
    foreach (sources_for_user((int)$u['id']) as $s) {
        if (!source_route_allowed($keyType, $s, (int)$u['id'])) { continue; }
        $srcModels = json_decode((string)$s['models'], true);
        if (is_array($srcModels)) {
            foreach ($srcModels as $m) {
                if ((string)$m === '*') continue;
                $models[] = ['id' => model_id_for_tier((int)$s['tier'], (string)$m), 'source' => (string)$s['name'], 'tier' => (int)$s['tier']];
            }
        }
    }
    $seen = [];
    $deduped = [];
    foreach ($models as $m) {
        if (isset($seen[$m['id']])) continue;
        $seen[$m['id']] = true;
        $deduped[] = $m;
    }
    api_ok([
        'models' => $deduped,
        'key' => ['id' => (int)$key['id'], 'name' => (string)$key['name'], 'type_name' => key_type_name($keyType)],
    ]);
}

if ($route === 'sources') {
    $u = api_require_user();
    require_once __DIR__ . '/../../common/model-meta.php';
    $stmt = db()->prepare('SELECT * FROM api_sources WHERE user_id = ? ORDER BY priority ASC, id ASC');
    $stmt->execute([(int)$u['id']]);
    $rows = $stmt->fetchAll();
    foreach ($rows as &$s) {
        $kst = db()->prepare('SELECT id, note, key_value, enabled, request_count, success_count, fail_count FROM source_keys WHERE source_id = ? ORDER BY id ASC');
        $kst->execute([(int)$s['id']]);
        $keys = $kst->fetchAll();
        foreach ($keys as &$k) {
            $k['key_value'] = key_decrypt((string)$k['key_value']);
            $k['enabled'] = (int)$k['enabled'] === 1;
        }
        unset($k);
        $s['keys'] = $keys;
        $s['vision_models'] = json_decode((string)($s['vision_models'] ?? '[]'), true) ?: [];
        // 模型标签：model_meta（前端弹窗展示勾选/测速结果）
        $s['model_meta'] = model_meta_for_source((int)$s['id']);
    }
    unset($s);
    api_ok(['sources' => $rows]);
}
