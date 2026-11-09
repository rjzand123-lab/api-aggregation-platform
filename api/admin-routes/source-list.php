<?php
/** 管理员 API 源列表路由 */
declare(strict_types=1);

require_once __DIR__ . '/../../common/relay.php';

if ($route === 'sources') {
    require_once __DIR__ . '/../../common/model-meta.php';
    $sources = db()->query('SELECT * FROM api_sources WHERE user_id IS NULL ORDER BY priority ASC, id ASC')->fetchAll();
    foreach ($sources as &$s) {
        $stmt = db()->prepare('SELECT id, note, key_value, enabled, request_count, success_count, fail_count FROM source_keys WHERE source_id = ? ORDER BY id ASC');
        $stmt->execute([(int)$s['id']]);
        $keys = $stmt->fetchAll();
        foreach ($keys as &$k) {
            $k['key_value'] = key_decrypt((string)$k['key_value']);
            $k['enabled'] = (int)$k['enabled'] === 1;
        }
        unset($k);
        $s['keys'] = $keys;
        // 模型标签：model_meta（前端弹窗展示勾选/测速结果）
        $s['model_meta'] = model_meta_for_source((int)$s['id']);
        // 反代判定由后端单一来源给出（relay_protocols），前端不再镜像协议表
        $s['is_relay'] = relay_is_relay_source($s);
        $s['relay_name'] = $s['is_relay']
            ? (string)(relay_protocols()[(string)$s['protocol']]['name'] ?? $s['protocol']) : '';
    }
    unset($s);
    api_ok(['sources' => $sources]);
}
