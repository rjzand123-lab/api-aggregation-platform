<?php
/**
 * 反代渠道列表路由（admin/relay.html「已配置的反代渠道」表）
 *
 * 职责：把 api_sources 里「协议已登记为反代」的全局源（user_id IS NULL）投影成
 * 前端可读行：协议展示名、账号标签（从首把启用密钥解密后提取）、全部密钥明细
 * （id/备注/账号标签/启停）、模型行（vision + 积分倍率）、密钥数、模型数。
 * 只读；新增/编辑/启停/删除仍走 source_save / source_toggle / source_delete。
 *
 * 关联：common/relay.php（反代判定单一来源）、common/relay-account.php（账号标签）、
 *       common/model-meta.php（模型 vision/multiplier）、
 *       api/admin-routes/source-list.php（密钥解密方式一致）、static/js/admin-relay*.js。
 */
declare(strict_types=1);

require_once __DIR__ . '/../../common/relay.php';
require_once __DIR__ . '/../../common/relay-account.php';
require_once __DIR__ . '/../../common/model-meta.php';

/**
 * 组装反代源行（保持 priority ASC, id ASC 顺序）。
 *
 * @return list<array<string,mixed>>
 */
function relay_source_items(): array
{
    $protocols = relay_protocols();
    $rows = db()->query('SELECT * FROM api_sources WHERE user_id IS NULL ORDER BY priority ASC, id ASC')->fetchAll();
    $items = [];
    foreach ($rows as $s) {
        if (!relay_is_relay_source($s)) {
            continue;
        }
        $protocol = (string)$s['protocol'];
        $stmt = db()->prepare('SELECT id, note, key_value, enabled FROM source_keys WHERE source_id = ? ORDER BY id ASC');
        $stmt->execute([(int)$s['id']]);
        $keys = $stmt->fetchAll();

        // 账号：第一把启用密钥解密后交给 relay_account_label（绝不回显完整凭据）
        $account = '—';
        $enabledKeys = 0;
        $keyRows = [];
        foreach ($keys as $k) {
            $label = relay_account_label($protocol, key_decrypt((string)$k['key_value']));
            $keyRows[] = [
                'id'      => (int)$k['id'],
                'note'    => (string)$k['note'],
                'account' => $label,
                'enabled' => (int)$k['enabled'] === 1,
            ];
            if ((int)$k['enabled'] !== 1) {
                continue;
            }
            $enabledKeys++;
            if ($account === '—') {
                $account = $label;
            }
        }

        $models = json_decode((string)$s['models'], true);
        $models = is_array($models)
            ? array_values(array_filter($models, static fn($m): bool => is_string($m) && $m !== ''))
            : [];

        // 模型行：models 里每个模型 + model_meta 的 vision/multiplier（倍率 NULL=上游未提供）
        $meta = model_meta_for_source((int)$s['id']);
        $modelRows = [];
        foreach ($models as $m) {
            $modelRows[] = [
                'id'         => $m,
                'vision'     => (int)($meta[$m]['vision'] ?? 0) === 1,
                'multiplier' => $meta[$m]['multiplier'] ?? null,
            ];
        }

        $items[] = [
            'id'            => (int)$s['id'],
            'name'          => (string)$s['name'],
            'protocol'      => $protocol,
            'protocol_name' => (string)($protocols[$protocol]['name'] ?? $protocol),
            'account'       => $account,
            'keys'          => $keyRows,
            'base_url'      => (string)$s['base_url'],
            'enabled'       => (int)$s['status'] === 1,
            'key_count'     => $enabledKeys,
            'models'        => $models,
            'model_rows'    => $modelRows,
            'model_count'   => count($models),
            'priority'      => (int)$s['priority'],
        ];
    }
    return $items;
}

if ($route === 'relay_sources') {
    $items = relay_source_items();
    api_ok(['items' => $items, 'total' => count($items)]);
}

api_err('未知接口', 404);
