<?php
/** 用户密钥管理路由 */
declare(strict_types=1);

if ($route === 'keys') {
    $u = api_require_user();
    $stmt = db()->prepare("SELECT id, name, key_type, key_tiers, ds_opt, rep_detect, prefer, '' AS key_value, enabled, daily_limit, request_count, quota_limit, quota_used, created_at FROM client_keys WHERE user_id = ? ORDER BY id DESC");
    $stmt->execute([(int)$u['id']]);
    $rows = $stmt->fetchAll();
    foreach ($rows as &$row) {
        $row['key_type'] = $row['key_type'] !== null ? (int)$row['key_type'] : null;
        $row['type_name'] = key_type_name($row['key_type']);
        $row['tiers'] = tier_mask_to_array((int)$row['key_tiers']); // 可勾选的公共档位（复选回显）
        $row['enabled'] = (int)$row['enabled'] === 1;
        $row['ds_opt'] = (int)$row['ds_opt'] === 1;
        $row['rep_detect'] = (int)$row['rep_detect'] === 1;
        $row['prefer'] = (string)$row['prefer'] === 'coding' ? 'coding' : 'chat';
        $row['request_count'] = (int)$row['request_count'];
        $row['daily_limit'] = (int)$row['daily_limit'];
        $row['quota_limit'] = (float)$row['quota_limit'];
        $row['quota_used'] = (float)$row['quota_used'];
    }
    unset($row);
    api_ok(['keys' => $rows]);
}

if ($route === 'key_create') {
    $u = api_require_user();
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $body = api_body();
    $name = trim((string)($body['name'] ?? ''));
    $daily = (int)($body['daily_limit'] ?? 0);
    $dsOpt = (int)($body['ds_opt'] ?? 0);
    $repDetect = (int)($body['rep_detect'] ?? 0);
    $prefer = ($body['prefer'] ?? '') === 'coding' ? 'coding' : 'chat';
    if ($daily < 0) { api_err('日限额不能为负数', 400); }
    if ($daily > 1000000) { api_err('日限额过大（上限 100 万次/日）', 400); }
    if ($name === '') { api_err('备注名不能为空', 400); }

    // 反代（6）与公共档位可并存：反代只决定"能不能走反代源"，档位掩码决定"能走哪些普通源"。
    $relay = (int)($body['key_type'] ?? -1) === 6;
    if ($relay && !user_can_create_key_type($u, 6)) { api_err('你的账号未开通反代渠道权限', 403); }
    // 多选档位：tiers=[0,1,2]；未传则兼容旧的单档位 key_type
    $tiers = $body['tiers'] ?? null;
    if (!is_array($tiers)) {
        $kt = (int)($body['key_type'] ?? -1);
        $tiers = ($kt >= 0 && $kt <= 2) ? [$kt] : [];
    }
    $keyTiers = tier_array_to_mask($tiers);
    // 纯反代密钥允许不带公共档位；普通密钥至少要勾一档
    if (!$relay && $keyTiers === 0) { api_err('请至少选择一个模型档位', 400); }
    // 服务端二次校验：档位必须在等级允许集合内（前端灰选/篡改一律不认）
    $allowed = user_level_tier_mask((int)$u['level']);
    if (($keyTiers & ~$allowed) !== 0) {
        api_err('你的等级（' . level_name((int)$u['level']) . '）不允许勾选该档位', 403);
    }
    $keyType = $relay ? 6 : key_type_from_mask($keyTiers);

    $key = 'sk-' . bin2hex(random_bytes(24));
    try {
        db()->prepare('INSERT INTO client_keys (user_id, name, key_value, key_type, key_tiers, ds_opt, rep_detect, prefer, daily_limit, enabled) VALUES (?,?,?,?,?,?,?,?,?,1)')
            ->execute([(int)$u['id'], $name, key_hash($key), $keyType, $keyTiers, $dsOpt ? 1 : 0, $repDetect ? 1 : 0, $prefer, $daily]);
    } catch (\PDOException $e) {
        if ($e->getCode() === '23000') { api_err('密钥已存在', 400); }
        error_log('[user key_create] ' . $e->getMessage());
        api_err('创建失败，请稍后重试', 500);
    }
    cache_clear('keys');
    api_ok(['id' => (int)db()->lastInsertId(), 'key_value' => $key]);
}

if ($route === 'key_toggle') {
    $u = api_require_user();
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $body = api_body();
    $kid = (int)($body['key_id'] ?? 0);
    $stmt = db()->prepare('UPDATE client_keys SET enabled = 1 - enabled WHERE id = ? AND user_id = ?');
    $stmt->execute([$kid, (int)$u['id']]);
    if ($stmt->rowCount() === 0) { api_err('密钥不存在或无权操作', 404); }
    cache_clear('keys');
    api_ok();
}

if ($route === 'key_ds_toggle') {
    $u = api_require_user();
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $body = api_body();
    $kid = (int)($body['key_id'] ?? 0);
    $stmt = db()->prepare('UPDATE client_keys SET ds_opt = 1 - ds_opt WHERE id = ? AND user_id = ?');
    $stmt->execute([$kid, (int)$u['id']]);
    if ($stmt->rowCount() === 0) { api_err('密钥不存在或无权操作', 404); }
    cache_clear('keys');
    api_ok();
}

if ($route === 'key_rep_toggle') {
    $u = api_require_user();
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $body = api_body();
    $kid = (int)($body['key_id'] ?? 0);
    // 复读熔断开关：检测到模型复读死循环时强制截断输出（密钥级，默认关=原样透传）
    $stmt = db()->prepare('UPDATE client_keys SET rep_detect = 1 - rep_detect WHERE id = ? AND user_id = ?');
    $stmt->execute([$kid, (int)$u['id']]);
    if ($stmt->rowCount() === 0) { api_err('密钥不存在或无权操作', 404); }
    cache_clear('keys');
    api_ok();
}

if ($route === 'key_prefer_toggle') {
    $u = api_require_user();
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $body = api_body();
    $kid = (int)($body['key_id'] ?? 0);
    // 密钥用途切换：chat=聊天(默认排序) / coding=编程倾向(模型按参考分降序)
    $stmt = db()->prepare("UPDATE client_keys SET prefer = IF(prefer = 'coding', 'chat', 'coding') WHERE id = ? AND user_id = ?");
    $stmt->execute([$kid, (int)$u['id']]);
    if ($stmt->rowCount() === 0) { api_err('密钥不存在或无权操作', 404); }
    cache_clear('keys');
    api_ok();
}

if ($route === 'key_delete') {
    $u = api_require_user();
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $body = api_body();
    $kid = (int)($body['key_id'] ?? 0);
    $stmt = db()->prepare('DELETE FROM client_keys WHERE id = ? AND user_id = ?');
    $stmt->execute([$kid, (int)$u['id']]);
    if ($stmt->rowCount() === 0) { api_err('密钥不存在或无权操作', 404); }
    cache_clear('keys');
    api_ok();
}

/**
 * 修改已有密钥的模型档位（用户端）。
 * 只改档位、密钥值不变；服务端按本人等级二次校验，越界 403。
 * 反代密钥（key_type=6）不参与公共档位，直接拒绝。
 */
if ($route === 'key_tiers_update') {
    $u = api_require_user();
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $body = api_body();
    $kid = (int)($body['key_id'] ?? 0);
    $stmt = db()->prepare('SELECT id, key_type, key_tiers FROM client_keys WHERE id = ? AND user_id = ?');
    $stmt->execute([$kid, (int)$u['id']]);
    $row = $stmt->fetch();
    if (!$row) { api_err('密钥不存在或无权操作', 404); }
    $isRelay = (int)$row['key_type'] === 6;
    // relay 显式传入时按它切换反代属性；未传保持原状（兼容旧前端）
    $wantRelay = array_key_exists('relay', $body) ? ((int)$body['relay'] === 1) : $isRelay;
    if ($wantRelay && !user_can_create_key_type($u, 6)) { api_err('你的账号未开通反代渠道权限', 403); }
    $tiers = $body['tiers'] ?? null;
    if (!is_array($tiers)) { api_err('请选择模型档位', 400); }
    $mask = tier_array_to_mask($tiers);
    // 纯反代密钥允许 0 档（只走反代源）；普通密钥必须至少一档
    if (!$wantRelay && $mask === 0) { api_err('请至少选择一个模型档位', 400); }
    $allowed = user_level_tier_mask((int)$u['level']);
    // 只允许保留历史已有档位，禁止新增越权档位
    $curMask = (int)($row['key_tiers'] ?? 0);
    if (($mask & ~($allowed | $curMask)) !== 0) {
        api_err('你的等级（' . level_name((int)$u['level']) . '）不允许勾选该档位', 403);
    }
    // 反代属性按前端开关决定；保持 6 时不会被降级
    $newType = $wantRelay ? 6 : key_type_from_mask($mask);
    db()->prepare('UPDATE client_keys SET key_tiers = ?, key_type = ? WHERE id = ? AND user_id = ?')
        ->execute([$mask, $newType, $kid, (int)$u['id']]);
    cache_clear('keys');
    api_ok(['tiers' => tier_mask_to_array($mask)]);
}
