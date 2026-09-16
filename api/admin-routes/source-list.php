<?php
/** 管理员 API 源列表路由 */
declare(strict_types=1);

if ($route === 'sources') {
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
    }
    unset($s);
    api_ok(['sources' => $sources]);
}
