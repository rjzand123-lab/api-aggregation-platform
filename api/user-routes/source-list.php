<?php
/** 用户 API 源列表和模型查询路由 */
declare(strict_types=1);

require_once __DIR__ . '/../../common/relay.php';

require_once __DIR__ . '/../../common/model-tiers.php';
require_once __DIR__ . '/../../common/model-resolve.php';
require_once __DIR__ . '/../../common/model-meta.php';

/** 裸名清单（expose_bare_model_ids=1）：目录可见 ∩ 该密钥可达，一模型一行，与 /v1/models 同源 */
function user_models_bare(?int $keyType, int $userId): array
{
    $out = [];
    foreach (model_visible_models($keyType, $userId) as $m) {
        $out[] = [
            'id'     => (string)$m['id'],
            'source' => (string)($m['_source'] ?? ''),
            'tier'   => (int)($m['_tier'] ?? 0),
        ];
    }
    return $out;
}

/** 档位前缀清单（expose_bare_model_ids=0 回滚分支）：逐源拼接 model_id_for_tier 后按 ID 去重 */
function user_models_legacy(?int $keyType, int $userId): array
{
    $models = [];
    foreach (sources_for_user($userId) as $s) {
        if (!source_route_allowed($keyType, $s, $userId)) { continue; }
        $srcModels = json_decode((string)$s['models'], true);
        if (is_array($srcModels)) {
            // 档位声明随模型一起返回：用户后台要显示「该模型支持哪些思考档位」
            $meta = model_meta_for_source((int)$s['id']);
            foreach ($srcModels as $m) {
                if ((string)$m === '*') continue;
                $models[] = [
                    'id' => model_id_for_tier((int)$s['tier'], (string)$m),
                    'source' => (string)$s['name'],
                    'tier' => (int)$s['tier'],
                    'effort' => model_meta_effort_options((string)($meta[(string)$m]['effort_json'] ?? '')),
                ];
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
    return $deduped;
}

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
    // 多档位密钥：把掩码写进请求级上下文，model_visible_models 内的权限判断按多选结果走
    $GLOBALS['KEY_TIER_MASK'] = key_tier_mask($key);
    // 与 /v1/models 统一：始终按命名模式输出前缀 ID
    $models = user_models_legacy($keyType, (int)$u['id']);
    $tierMask = (int)$GLOBALS['KEY_TIER_MASK'];
    api_ok([
        'models' => $models,
        'key' => [
            'id' => (int)$key['id'],
            'name' => (string)$key['name'],
            'type_name' => key_type_name($keyType),
            'tiers' => tier_mask_to_array($tierMask),
            'tiers_text' => implode('+', array_map(static fn($t) => ['免费', '中等', '高级', '付费'][$t] ?? '', tier_mask_to_array($tierMask))),
        ],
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
        // 反代判定由后端单一来源给出（relay_protocols），前端不再镜像协议表
        $s['is_relay'] = relay_is_relay_source($s);
        $s['relay_name'] = $s['is_relay']
            ? (string)(relay_protocols()[(string)$s['protocol']]['name'] ?? $s['protocol']) : '';
    }
    unset($s);
    api_ok(['sources' => $rows]);
}
