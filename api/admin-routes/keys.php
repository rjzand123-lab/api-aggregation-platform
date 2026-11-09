<?php
/** 客户端密钥管理路由（管理员） */
declare(strict_types=1);

if ($route === 'keys') {
    $keys = db()->query('SELECT k.*, u.username AS owner_name FROM client_keys k LEFT JOIN users u ON u.id = k.user_id ORDER BY k.id DESC')->fetchAll();
    foreach ($keys as &$k) {
        $k['key_type'] = $k['key_type'] !== null ? (int)$k['key_type'] : null;
        $k['type_name'] = key_type_name($k['key_type']);
        $k['tiers'] = tier_mask_to_array((int)($k['key_tiers'] ?? 0)); // 复选回显用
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
    $userId = isset($b['user_id']) && (int)$b['user_id'] > 0 ? (int)$b['user_id'] : null;
    $daily = max(0, (int)($b['daily_limit'] ?? 0));
    if ($daily > 1000000) { api_err('日限额过大（上限 100 万次/日）', 400); }
    $dsOpt = !empty($b['ds_opt']) ? 1 : 0;
    $repDetect = (int)($b['rep_detect'] ?? 0) ? 1 : 0; // 与用户端 key_create 一致：显式 int 转换，字符串 "0" 不会误判
    $prefer = ($b['prefer'] ?? '') === 'coding' ? 'coding' : 'chat';

    // 多选档位：tiers 数组优先，未传兼容旧 key_type；反代(6) 仍走单独授权
    $relay = (int)($b['key_type'] ?? -1) === 6;
    $tiersIn = $b['tiers'] ?? null;
    if (!is_array($tiersIn)) {
        $kt = (int)($b['key_type'] ?? -1);
        $tiersIn = ($kt >= 0 && $kt <= 3) ? [$kt] : [];
    }
    $keyTiers = tier_array_to_mask($tiersIn);
    // 纯反代密钥允许 0 档；普通密钥至少一档
    if (!$relay && $keyTiers === 0) { api_err('请至少选择一个模型档位', 400); }

    if ($relay && $userId !== null) {
        $ux0 = db()->prepare('SELECT level FROM users WHERE id = ?');
        $ux0->execute([$userId]);
        $lv0 = (int)$ux0->fetchColumn();
        if ($lv0 < 4) { api_err('仅特权等级（level 4）的用户可创建反代密钥', 403); }
    }

    $ownerLevel = 4; // 超级密钥（不绑定用户）= 全权限，不受用户等级限制
    if ($userId !== null) {
        $ux = db()->prepare('SELECT id, level FROM users WHERE id = ?');
        $ux->execute([$userId]);
        $owner = $ux->fetch();
        if (!$owner) { api_err('所选用户不存在', 404); }
        $ownerLevel = (int)$owner['level'];
        // 服务端二次校验：密钥档位不得超出所属用户等级允许范围（防越权发放付费/高级档）
        if (($keyTiers & ~user_level_tier_mask($ownerLevel)) !== 0) {
            api_err('该用户等级（' . level_name($ownerLevel) . '）不允许勾选所选档位', 403);
        }
    }

    $key = 'sk-' . bin2hex(random_bytes(24));
    // 超级密钥（不绑定用户）= 全权限：key_type 存 NULL、档位掩码 15
    $storeType = $userId === null ? null : ($relay ? 6 : key_type_from_mask($keyTiers));
    $storeTiers = $userId === null ? 15 : $keyTiers;
    db()->prepare('INSERT INTO client_keys (user_id, name, key_value, key_type, key_tiers, ds_opt, rep_detect, prefer, daily_limit, enabled) VALUES (?,?,?,?,?,?,?,?,?,1)')
        ->execute([$userId, $name, key_hash($key), $storeType, $storeTiers, $dsOpt, $repDetect, $prefer, $daily]);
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
        $cur = db()->prepare('SELECT k.key_type, k.key_tiers, k.user_id, u.level AS owner_level FROM client_keys k LEFT JOIN users u ON u.id = k.user_id WHERE k.id = ?');
        $cur->execute([$id]);
        $curRow = $cur->fetch();
        if (!$curRow) { api_err('密钥不存在', 404); }
        if ($curRow['key_type'] === null) { api_err('超级密钥已是全权限，无需修改类型', 400); }
        // 反代属性：前端显式传 relay 时按它切换；否则已是反代的保持反代
        $relay = array_key_exists('relay', $b)
            ? ((int)$b['relay'] === 1)
            : ((int)$curRow['key_type'] === 6 || (int)($b['key_type'] ?? -1) === 6);
        if ($relay && $curRow['user_id'] !== null && (int)$curRow['owner_level'] < 4) {
            api_err('仅特权等级（level 4）的用户可拥有反代密钥', 403);
        }
        $tiersIn = $b['tiers'] ?? null;
        if (!is_array($tiersIn)) {
            $kt = (int)($b['key_type'] ?? -1);
            $tiersIn = ($kt >= 0 && $kt <= 3) ? [$kt] : [];
        }
        $keyTiers = tier_array_to_mask($tiersIn);
        if (!$relay && $keyTiers === 0) { api_err('请至少选择一个模型档位', 400); }
        if ($curRow['user_id'] !== null) {
            $ownerLevel = (int)$curRow['owner_level'];
            // 允许保留「历史上已授过、但按新规则超出当前等级」的档位（如旧全权限密钥含付费档），
            // 只禁止新增越权档位——否则管理员一保存就会把老密钥悄悄降权。
            $curMask = (int)($curRow['key_tiers'] ?? 0);
            if (($keyTiers & ~(user_level_tier_mask($ownerLevel) | $curMask)) !== 0) {
                api_err('该用户等级（' . level_name($ownerLevel) . '）不允许勾选所选档位', 403);
            }
        }
        $keyType = $relay ? 6 : key_type_from_mask($keyTiers);
        $stmt = db()->prepare('UPDATE client_keys SET key_type = ?, key_tiers = ? WHERE id = ?');
        $stmt->execute([$keyType, $keyTiers, $id]);
        // 前面已确认密钥存在：即使新值与旧值相同（rowCount=0）也算成功，不能误报「密钥不存在」
        $affected = 1;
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