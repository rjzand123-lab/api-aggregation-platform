<?php
/** 客户端密钥管理路由（管理员） */
declare(strict_types=1);

if ($route === 'keys') {
    $keys = db()->query('SELECT k.*, u.username AS owner_name FROM client_keys k LEFT JOIN users u ON u.id = k.user_id ORDER BY k.id DESC')->fetchAll();
    foreach ($keys as &$k) {
        $k['key_type'] = $k['key_type'] !== null ? (int)$k['key_type'] : null;
        $k['type_name'] = key_type_name($k['key_type']);
        $k['enabled'] = (int)$k['enabled'] === 1;
        $k['ds_opt'] = (int)$k['ds_opt'] === 1;
        $k['rep_detect'] = (int)$k['rep_detect'] === 1;
        $k['prefer'] = (string)$k['prefer'] === 'coding' ? 'coding' : 'chat';
        $k['request_count'] = (int)$k['request_count'];
        $k['daily_limit'] = (int)$k['daily_limit'];
        $k['key_value'] = ''; // 哈希存储，明文仅创建时展示一次
    }
    unset($k);
    api_ok(['keys' => $keys]);
}

if ($route === 'key_create') {
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $b = api_body();
    $name = trim((string)($b['name'] ?? ''));
    if ($name === '') { api_err('名称不能为空'); }
    $keyType = (int)($b['key_type'] ?? 0);
    if (!in_array($keyType, [0, 1, 2, 3, 4, 5, 6], true)) { api_err('密钥类型不合法', 400); }
    $userId = isset($b['user_id']) && (int)$b['user_id'] > 0 ? (int)$b['user_id'] : null;
    $daily = max(0, (int)($b['daily_limit'] ?? 0));
    if ($daily > 1000000) { api_err('日限额过大（上限 100 万次/日）', 400); }
    $dsOpt = !empty($b['ds_opt']) ? 1 : 0;
    $repDetect = (int)($b['rep_detect'] ?? 0) ? 1 : 0; // 与用户端 key_create 一致：显式 int 转换，字符串 "0" 不会误判
    $prefer = ($b['prefer'] ?? '') === 'coding' ? 'coding' : 'chat';
    if ($userId !== null) {
        $ux = db()->prepare('SELECT id FROM users WHERE id = ?');
        $ux->execute([$userId]);
        if (!$ux->fetch()) { api_err('所选用户不存在', 404); }
    }
    $key = 'sk-' . bin2hex(random_bytes(24));
    // 超级密钥（不绑定用户）= 全权限：key_type 存 NULL
    $storeType = $userId === null ? null : $keyType;
    db()->prepare('INSERT INTO client_keys (user_id, name, key_value, key_type, ds_opt, rep_detect, prefer, daily_limit, enabled) VALUES (?,?,?,?,?,?,?,?,1)')
        ->execute([$userId, $name, key_hash($key), $storeType, $dsOpt, $repDetect, $prefer, $daily]);
    cache_clear('keys');
    api_ok(['id' => (int)db()->lastInsertId(), 'key_value' => $key]);
}

if ($route === 'key_toggle' || $route === 'key_delete' || $route === 'key_type_update' || $route === 'key_ds_toggle' || $route === 'key_rep_toggle' || $route === 'key_prefer_toggle') {
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $b = api_body();
    $id = (int)($b['id'] ?? 0);
    if ($id <= 0) { api_err('ID 无效'); }

    $affected = 0;
    if ($route === 'key_delete') {
        $stmt = db()->prepare('DELETE FROM client_keys WHERE id = ?');
        $stmt->execute([$id]);
        $affected = $stmt->rowCount();
    } elseif ($route === 'key_toggle') {
        $stmt = db()->prepare('UPDATE client_keys SET enabled = 1 - enabled WHERE id = ?');
        $stmt->execute([$id]);
        $affected = $stmt->rowCount();
    } elseif ($route === 'key_type_update') {
        // 超级密钥（key_type 为 NULL）已是全权限，改类型只会收窄权限，直接拒绝
        $cur = db()->prepare('SELECT key_type FROM client_keys WHERE id = ?');
        $cur->execute([$id]);
        $curType = $cur->fetchColumn();
        if ($curType === null) { api_err('超级密钥已是全权限，无需修改类型', 400); }
        $keyType = (int)($b['key_type'] ?? 0);
        if (!in_array($keyType, [0, 1, 2, 3, 4, 5, 6], true)) { api_err('密钥类型不合法', 400); }
        $stmt = db()->prepare('UPDATE client_keys SET key_type = ? WHERE id = ?');
        $stmt->execute([$keyType, $id]);
        $affected = $stmt->rowCount();
    } elseif ($route === 'key_ds_toggle') {
        $stmt = db()->prepare('UPDATE client_keys SET ds_opt = 1 - ds_opt WHERE id = ?');
        $stmt->execute([$id]);
        $affected = $stmt->rowCount();
    } elseif ($route === 'key_rep_toggle') {
        // 复读熔断开关：检测到模型复读死循环时强制截断输出（密钥级，默认关=原样透传）
        $stmt = db()->prepare('UPDATE client_keys SET rep_detect = 1 - rep_detect WHERE id = ?');
        $stmt->execute([$id]);
        $affected = $stmt->rowCount();
    } elseif ($route === 'key_prefer_toggle') {
        // 密钥用途切换：chat=聊天(默认排序) / coding=编程倾向(模型按参考分降序)
        $stmt = db()->prepare("UPDATE client_keys SET prefer = IF(prefer = 'coding', 'chat', 'coding') WHERE id = ?");
        $stmt->execute([$id]);
        $affected = $stmt->rowCount();
    }
    if ($affected === 0) { api_err('密钥不存在', 404); }
    cache_clear('keys');
    api_ok();
}

/** 批量操作：作废(停用)/启用/删除。ids 为密钥 id 数组，全部参数化，无外部拼接 */
if ($route === 'key_batch') {
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $b = api_body();
    $action = (string)($b['action'] ?? '');
    $ids = array_values(array_unique(array_filter(array_map('intval', (array)($b['ids'] ?? [])), static fn($x) => $x > 0)));
    if ($ids === []) { api_err('请选择至少一个密钥'); }
    if (!in_array($action, ['delete', 'disable', 'enable'], true)) { api_err('操作不合法', 400); }
    $ph = implode(',', array_fill(0, count($ids), '?'));
    if ($action === 'delete') {
        db()->prepare("DELETE FROM client_keys WHERE id IN ($ph)")->execute($ids);
    } else {
        $v = $action === 'disable' ? 0 : 1;
        db()->prepare("UPDATE client_keys SET enabled = ? WHERE id IN ($ph)")->execute([$v, ...$ids]);
    }
    cache_clear('keys');
    api_ok(['n' => count($ids)]);
}