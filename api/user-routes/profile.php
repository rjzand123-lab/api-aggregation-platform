<?php
/** 用户个人信息和统计路由 */
declare(strict_types=1);

/** 执行 balance_logs 消费聚合查询 → [键 => 金额] 映射（键：日期/小时/“日期|模型”） */
function cost_map(PDOStatement $stmt, int $uid): array
{
    $stmt->execute([$uid]);
    $map = [];
    foreach ($stmt->fetchAll() as $r) {
        $key = isset($r['model']) ? (string)($r['d'] ?? $r['h']) . '|' . $r['model'] : (string)($r['d'] ?? $r['h']);
        $map[$key] = (float)$r['cost'];
    }
    return $map;
}

if ($route === 'me') {
    $u = api_require_user();
    $stmt = db()->prepare(
        "SELECT COALESCE(SUM(r.prompt_tokens),0) AS p, COALESCE(SUM(r.cached_tokens),0) AS cached,
                COALESCE(SUM(r.completion_tokens),0) AS c
         FROM request_logs r JOIN client_keys k ON k.id = r.client_key_id
         WHERE k.user_id = ? AND r.status = 1 AND r.created_at >= CURDATE()"
    );
    $stmt->execute([(int)$u['id']]);
    $todayRow = $stmt->fetch();
    $todayPrompt = (int)$todayRow['p'];
    $todayCached = (int)$todayRow['cached'];
    // 今日消费金额（钱包流水，type=consume 时 amount 为负，-amount 即消费）
    $stmtCost = db()->prepare(
        'SELECT COALESCE(SUM(-amount),0) FROM balance_logs
         WHERE user_id = ? AND type = \'consume\' AND created_at >= CURDATE()'
    );
    $stmtCost->execute([(int)$u['id']]);
    $todaySpent = (float)$stmtCost->fetchColumn();
    api_ok([
        'id'        => (int)$u['id'],
        'username'  => $u['username'],
        'level'     => (int)$u['level'],
        'level_name' => level_name((int)$u['level']),
        'keys'      => user_key_count((int)$u['id']),
        'used_today' => user_used_today((int)$u['id']),
        'today_cached'   => $todayCached,
        'today_uncached' => max(0, $todayPrompt - $todayCached),
        'today_hit_rate' => $todayPrompt > 0 ? round($todayCached / $todayPrompt * 100, 1) : 0,
        'today_spent'    => $todaySpent,
        // 今日 Token 合计（输入+输出，概览页 KPI 用）与钱包余额
        'today_tokens'   => $todayPrompt + (int)$todayRow['c'],
        'balance'        => (float)$u['balance'],
        'granted_balance' => (float)($u['granted_balance'] ?? 0),
        // 反代权限：true 时密钥表单才出现「反代」类型（管理员在用户页逐人开启）
        'relay_enabled'  => (int)($u['relay_enabled'] ?? 0) === 1,
    ]);
}

/* 概览页图表数据：近 7 天天级用量（请求数 / Token / 缓存命中 / 消费）。
   单独路由而非常驻 me，避免每个用户页面都多跑两次聚合查询。 */
if ($route === 'overview') {
    $u = api_require_user();
    $uid = (int)$u['id'];

    $stmt = db()->prepare(
        "SELECT DATE(r.created_at) AS d,
                COUNT(*) AS req,
                COALESCE(SUM(r.prompt_tokens + r.completion_tokens),0) AS tok,
                COALESCE(SUM(r.cached_tokens),0) AS cached,
                COALESCE(SUM(r.prompt_tokens),0) AS prompt
         FROM request_logs r JOIN client_keys k ON k.id = r.client_key_id
         WHERE k.user_id = ? AND r.status = 1 AND r.created_at >= DATE_SUB(CURDATE(), INTERVAL 6 DAY)
         GROUP BY DATE(r.created_at) ORDER BY d ASC"
    );
    $stmt->execute([$uid]);
    $useByDay = [];
    foreach ($stmt->fetchAll() as $r) {
        $useByDay[(string)$r['d']] = $r;
    }

    $stmtCost = db()->prepare(
        "SELECT DATE(created_at) AS d, COALESCE(SUM(-amount),0) AS cost
         FROM balance_logs
         WHERE user_id = ? AND type = 'consume' AND created_at >= DATE_SUB(CURDATE(), INTERVAL 6 DAY)
         GROUP BY DATE(created_at)"
    );
    $stmtCost->execute([$uid]);
    $costByDay = [];
    foreach ($stmtCost->fetchAll() as $r) {
        $costByDay[(string)$r['d']] = (float)$r['cost'];
    }

    $trend = [];
    for ($i = 6; $i >= 0; $i--) {
        $day = date('Y-m-d', strtotime('-' . $i . ' day'));
        $row = $useByDay[$day] ?? null;
        $trend[] = [
            'd'      => $day,
            'req'    => (int)($row['req'] ?? 0),
            'tok'    => (int)($row['tok'] ?? 0),
            'cached' => (int)($row['cached'] ?? 0),
            'prompt' => (int)($row['prompt'] ?? 0),
            'cost'   => $costByDay[$day] ?? 0.0,
        ];
    }
    api_ok(['trend' => $trend]);
}

if ($route === 'tokens') {
    $u = api_require_user();
    
    // 总计
    $stmt = db()->prepare(
        'SELECT COALESCE(SUM(r.prompt_tokens),0) AS p, COALESCE(SUM(r.completion_tokens),0) AS c, COALESCE(SUM(r.cached_tokens),0) AS cached
         FROM request_logs r JOIN client_keys k ON k.id = r.client_key_id
         WHERE k.user_id = ? AND r.status = 1'
    );
    $stmt->execute([(int)$u['id']]);
    $row = $stmt->fetch();
    $prompt = (int)$row['p'];
    $completion = (int)$row['c'];
    $cached = (int)$row['cached'];
    
    // 每日数据（近 14 天）
    $stmt = db()->prepare(
        "SELECT DATE(r.created_at) AS d,
                COALESCE(SUM(r.prompt_tokens),0) AS p,
                COALESCE(SUM(r.completion_tokens),0) AS c,
                COALESCE(SUM(r.cached_tokens),0) AS cached
         FROM request_logs r JOIN client_keys k ON k.id = r.client_key_id
         WHERE k.user_id = ? AND r.status = 1 AND r.created_at >= DATE_SUB(CURDATE(), INTERVAL 13 DAY)
         GROUP BY DATE(r.created_at) ORDER BY d ASC"
    );
    $stmt->execute([(int)$u['id']]);
    $dailyRows = $stmt->fetchAll();
    
    // 每小时数据（今日）
    $stmtHour = db()->prepare(
        "SELECT HOUR(r.created_at) AS h,
                COALESCE(SUM(r.prompt_tokens),0) AS p,
                COALESCE(SUM(r.completion_tokens),0) AS c,
                COALESCE(SUM(r.cached_tokens),0) AS cached
         FROM request_logs r JOIN client_keys k ON k.id = r.client_key_id
         WHERE k.user_id = ? AND r.status = 1 AND r.created_at >= CURDATE()
         GROUP BY HOUR(r.created_at) ORDER BY h ASC"
    );
    $stmtHour->execute([(int)$u['id']]);
    $hourlyRows = $stmtHour->fetchAll();
    
    // 按模型细分 - 每日
    $stmtDayModels = db()->prepare(
        "SELECT DATE(r.created_at) AS d, r.model,
                COALESCE(SUM(r.prompt_tokens),0) AS p,
                COALESCE(SUM(r.completion_tokens),0) AS c,
                COALESCE(SUM(r.cached_tokens),0) AS cached
         FROM request_logs r JOIN client_keys k ON k.id = r.client_key_id
         WHERE k.user_id = ? AND r.status = 1 AND r.created_at >= DATE_SUB(CURDATE(), INTERVAL 13 DAY)
         GROUP BY DATE(r.created_at), r.model ORDER BY d ASC, r.model"
    );
    $stmtDayModels->execute([(int)$u['id']]);
    $dayModelRows = $stmtDayModels->fetchAll();
    
    // 按模型细分 - 每小时
    $stmtHourModels = db()->prepare(
        "SELECT HOUR(r.created_at) AS h, r.model,
                COALESCE(SUM(r.prompt_tokens),0) AS p,
                COALESCE(SUM(r.completion_tokens),0) AS c,
                COALESCE(SUM(r.cached_tokens),0) AS cached
         FROM request_logs r JOIN client_keys k ON k.id = r.client_key_id
         WHERE k.user_id = ? AND r.status = 1 AND r.created_at >= CURDATE()
         GROUP BY HOUR(r.created_at), r.model ORDER BY h ASC, r.model"
    );
    $stmtHourModels->execute([(int)$u['id']]);
    $hourModelRows = $stmtHourModels->fetchAll();
    
    // 消费金额（balance_logs 每笔消费一条流水，type=consume 时 amount 为负）
    // 按天 / 按小时 / 按(天,模型) / 按(小时,模型) 聚合，与上方 token 窗口一致后按键合并
    $dayCost = cost_map(db()->prepare(
        "SELECT DATE(created_at) AS d, SUM(-amount) AS cost
         FROM balance_logs WHERE user_id = ? AND type = 'consume'
           AND created_at >= DATE_SUB(CURDATE(), INTERVAL 13 DAY)
         GROUP BY DATE(created_at)"
    ), (int)$u['id']);
    $hourCost = cost_map(db()->prepare(
        "SELECT HOUR(created_at) AS h, SUM(-amount) AS cost
         FROM balance_logs WHERE user_id = ? AND type = 'consume' AND created_at >= CURDATE()
         GROUP BY HOUR(created_at)"
    ), (int)$u['id']);
    $dayModelCost = cost_map(db()->prepare(
        "SELECT DATE(created_at) AS d, model, SUM(-amount) AS cost
         FROM balance_logs WHERE user_id = ? AND type = 'consume'
           AND created_at >= DATE_SUB(CURDATE(), INTERVAL 13 DAY)
         GROUP BY DATE(created_at), model"
    ), (int)$u['id']);
    $hourModelCost = cost_map(db()->prepare(
        "SELECT HOUR(created_at) AS h, model, SUM(-amount) AS cost
         FROM balance_logs WHERE user_id = ? AND type = 'consume' AND created_at >= CURDATE()
         GROUP BY HOUR(created_at), model"
    ), (int)$u['id']);
    foreach ($dailyRows as &$r)    { $r['cost'] = $dayCost[$r['d']] ?? 0.0; }     unset($r);
    foreach ($hourlyRows as &$r)   { $r['cost'] = $hourCost[(string)$r['h']] ?? 0.0; } unset($r);
    foreach ($dayModelRows as &$r) { $r['cost'] = $dayModelCost[$r['d'] . '|' . $r['model']] ?? 0.0; } unset($r);
    foreach ($hourModelRows as &$r){ $r['cost'] = $hourModelCost[(string)$r['h'] . '|' . $r['model']] ?? 0.0; } unset($r);
    
    api_ok([
        'total_prompt' => $prompt,
        'total_completion' => $completion,
        'total_cached' => $cached,
        'days' => $dailyRows,
        'hours' => $hourlyRows,
        'day_models' => $dayModelRows,
        'hour_models' => $hourModelRows,
    ]);
}
