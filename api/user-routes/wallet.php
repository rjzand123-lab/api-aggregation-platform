<?php
/**
 * 用户端钱包路由：余额概览与流水、卡密兑换、本密钥消费封顶
 * 封顶（quota_limit）是用户给自己某个密钥设的累计消费上限，钱仍从本人余额扣
 */
declare(strict_types=1);

require_once __DIR__ . '/../../common/billing.php';
require_once __DIR__ . '/../../common/balance-api.php';
require_once __DIR__ . '/../../common/redeem.php';
require_once __DIR__ . '/../../common/checkin.php';

/** 兑换失败原因 → 用户可读文案 */
function redeem_fail_text(string $reason): string
{
    return match ($reason) {
        'used'      => '该卡密已被使用',
        'void'     => '该卡密已作废',
        'not_found' => '卡密不存在，请核对后重试',
        default    => '卡密格式不正确',
    };
}

if ($route === 'wallet') {
    $u = api_require_user();
    $uid = (int)$u['id'];
    $w = billing_wallet($uid);

    $today = date('Y-m-d 00:00:00');
    $month = date('Y-m-01 00:00:00');
    $agg = db()->prepare(
        "SELECT
            COALESCE(SUM(-amount), 0) AS total,
            COALESCE(SUM(CASE WHEN created_at >= ? THEN -amount ELSE 0 END), 0) AS today,
            COALESCE(SUM(CASE WHEN created_at >= ? THEN -amount ELSE 0 END), 0) AS month,
            COALESCE(SUM(prompt_tokens), 0) AS total_prompt,
            COALESCE(SUM(cached_tokens), 0) AS total_cached,
            COALESCE(SUM(completion_tokens), 0) AS total_output,
            COALESCE(SUM(CASE WHEN created_at >= ? THEN prompt_tokens ELSE 0 END), 0) AS today_prompt,
            COALESCE(SUM(CASE WHEN created_at >= ? THEN cached_tokens ELSE 0 END), 0) AS today_cached,
            COALESCE(SUM(CASE WHEN created_at >= ? THEN completion_tokens ELSE 0 END), 0) AS today_output,
            COALESCE(SUM(CASE WHEN created_at >= ? THEN prompt_tokens ELSE 0 END), 0) AS month_prompt,
            COALESCE(SUM(CASE WHEN created_at >= ? THEN cached_tokens ELSE 0 END), 0) AS month_cached,
            COALESCE(SUM(CASE WHEN created_at >= ? THEN completion_tokens ELSE 0 END), 0) AS month_output
         FROM balance_logs WHERE user_id = ? AND type = 'consume'"
    );
    $agg->execute([$today, $month, $today, $today, $today, $month, $month, $month, $uid]);
    $sum = $agg->fetch();

    // 拆分金额：按当前费率反算 未命中/命中缓存/输出，并等比校准到流水总额
    [$tUnc, $tHit, $tOut] = billing_spend_parts($uid, null, (float)$sum['total']);
    [$dUnc, $dHit, $dOut] = billing_spend_parts($uid, $today, (float)$sum['today']);
    [$mUnc, $mHit, $mOut] = billing_spend_parts($uid, $month, (float)$sum['month']);

    $page = max(1, (int)($_GET['page'] ?? 1));
    $per  = 20;
    $resp = [
        'balance'   => $w['balance'],
        'granted'   => $w['granted'],
        'topped_up' => max(0, $w['balance'] - $w['granted']),
        'spent'     => [
            'total' => (float)$sum['total'], 'today' => (float)$sum['today'], 'month' => (float)$sum['month'],
            'total_prompt' => (int)$sum['total_prompt'], 'total_cached' => (int)$sum['total_cached'], 'total_output' => (int)$sum['total_output'],
            'today_prompt' => (int)$sum['today_prompt'], 'today_cached' => (int)$sum['today_cached'], 'today_output' => (int)$sum['today_output'],
            'month_prompt' => (int)$sum['month_prompt'], 'month_cached' => (int)$sum['month_cached'], 'month_output' => (int)$sum['month_output'],
            'total_uncached_cost' => $tUnc, 'total_hit_cost' => $tHit, 'total_output_cost' => $tOut,
            'today_uncached_cost' => $dUnc, 'today_hit_cost' => $dHit, 'today_output_cost' => $dOut,
            'month_uncached_cost' => $mUnc, 'month_hit_cost' => $mHit, 'month_output_cost' => $mOut,
        ],
        'enforce'   => billing_enforced() ? 1 : 0,
    ];

    if ((string)($_GET['mode'] ?? '') === 'summary') {
        // 按天汇总：一天一行（请求次数 + 消费 + 入账），点击进当天明细
        $cnt = db()->prepare('SELECT COUNT(DISTINCT DATE(created_at)) FROM balance_logs WHERE user_id = ?');
        $cnt->execute([$uid]);
        $pages = max(1, (int)ceil((int)$cnt->fetchColumn() / $per));
        $page  = min($page, $pages);
        $stmt = db()->prepare(
            "SELECT DATE(created_at) AS d,
                    SUM(type = 'consume') AS req_count,
                    SUM(CASE WHEN type = 'consume' THEN -amount ELSE 0 END) AS spent,
                    SUM(CASE WHEN amount > 0 THEN amount ELSE 0 END) AS income,
                    COUNT(*) AS total_count
             FROM balance_logs WHERE user_id = ?
             GROUP BY DATE(created_at) ORDER BY d DESC
             LIMIT " . $per . ' OFFSET ' . (($page - 1) * $per)
        );
        $stmt->execute([$uid]);
        $days = $stmt->fetchAll();
        foreach ($days as &$row) {
            $row['req_count']   = (int)$row['req_count'];
            $row['total_count'] = (int)$row['total_count'];
            $row['spent']       = (float)$row['spent'];
            $row['income']      = (float)$row['income'];
        }
        unset($row);
        $resp['days'] = $days;
    } else {
        // 全部明细：逐条流水（原展示逻辑）
        $cnt = db()->prepare('SELECT COUNT(*) FROM balance_logs WHERE user_id = ?');
        $cnt->execute([$uid]);
        $pages = max(1, (int)ceil((int)$cnt->fetchColumn() / $per));
        $page  = min($page, $pages);
        $stmt = db()->prepare(
            'SELECT type, amount, balance_after, grant_part, model, prompt_tokens, completion_tokens, cached_tokens, remark, created_at
             FROM balance_logs WHERE user_id = ? ORDER BY id DESC LIMIT ' . $per . ' OFFSET ' . (($page - 1) * $per)
        );
        $stmt->execute([$uid]);
        $logs = $stmt->fetchAll();
        foreach ($logs as &$l) {
            $l['amount']       = (float)$l['amount'];
            $l['balance_after'] = (float)$l['balance_after'];
            $l['grant_part']   = (float)$l['grant_part'];
        }
        unset($l);
        $resp['logs'] = $logs;
    }
    $resp['page']  = $page;
    $resp['pages'] = $pages;
    api_ok($resp);
}

if ($route === 'wallet_day') {
    $u = api_require_user();
    $uid  = (int)$u['id'];
    $date = (string)($_GET['date'] ?? '');
    if (!preg_match('/^\d{4}-\d{2}-\d{2}$/', $date)) { api_err('日期格式不正确'); }
    $page = max(1, (int)($_GET['page'] ?? 1));
    $per  = 20;
    $cnt = db()->prepare('SELECT COUNT(*) FROM balance_logs WHERE user_id = ? AND DATE(created_at) = ?');
    $cnt->execute([$uid, $date]);
    $pages = max(1, (int)ceil((int)$cnt->fetchColumn() / $per));
    $page  = min($page, $pages);
    $stmt = db()->prepare(
        'SELECT type, amount, balance_after, grant_part, model, prompt_tokens, completion_tokens, cached_tokens, remark, created_at
         FROM balance_logs WHERE user_id = ? AND DATE(created_at) = ? ORDER BY id DESC LIMIT ' . $per . ' OFFSET ' . (($page - 1) * $per)
    );
    $stmt->execute([$uid, $date]);
    $logs = $stmt->fetchAll();
    foreach ($logs as &$l) {
        $l['amount']       = (float)$l['amount'];
        $l['balance_after'] = (float)$l['balance_after'];
        $l['grant_part']   = (float)$l['grant_part'];
    }
    unset($l);
    api_ok(['date' => $date, 'logs' => $logs, 'page' => $page, 'pages' => $pages]);
}

if ($route === 'wallet_redeem') {
    $u = api_require_user();
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    if (throttle_locked('redeem')) { api_err('兑换尝试过于频繁，请 15 分钟后再试', 429); }
    $code = trim((string)(api_body()['code'] ?? ''));
    $uid = (int)$u['id'];
    try {
        $r = redeem_try($code, $uid, client_ip());
    } catch (Throwable $e) {
        throttle_fail('redeem');
        api_err('兑换失败，请稍后重试', 500);
    }
    if (!$r['ok']) {
        throttle_fail('redeem');
        api_err(redeem_fail_text($r['reason']));
    }
    throttle_clear('redeem');
    $w = billing_wallet($uid);
    api_ok(['amount' => $r['amount'], 'balance' => $w['balance'], 'granted' => $w['granted']]);
}

if ($route === 'checkin_status') {
    $u = api_require_user();
    $uid = (int)$u['id'];
    $today = checkin_today($uid);
    api_ok([
        'enabled' => checkin_enabled() ? 1 : 0,
        'done'    => $today !== null ? 1 : 0,
        'amount'  => $today['amount'] ?? 0,
        'range'   => checkin_range(),
    ]);
}

if ($route === 'checkin') {
    $u = api_require_user();
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    if (throttle_locked('checkin')) { api_err('签到尝试过于频繁，请 15 分钟后再试', 429); }
    $r = checkin_do((int)$u['id']);
    if (!$r['ok']) {
        throttle_fail('checkin');
        $msg = match ($r['reason']) {
            'disabled' => '签到功能未开启',
            'done'     => '今天已经签过到啦，明天再来吧',
            default    => '签到配置未生效，请联系管理员',
        };
        api_err($msg);
    }
    throttle_clear('checkin');
    $w = billing_wallet((int)$u['id']);
    api_ok(['amount' => $r['amount'], 'balance' => $w['balance'], 'granted' => $w['granted']]);
}

if ($route === 'key_quota') {
    $u = api_require_user();
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $b = api_body();
    $keyId = (int)($b['key_id'] ?? 0);
    $limit = round((float)($b['quota_limit'] ?? 0), 6);
    if ($keyId <= 0) { api_err('密钥 ID 无效'); }
    if ($limit < 0 || $limit > 1000000) { api_err('封顶金额须为 0 至 100 万之间的数字（元，0=不限）'); }
    // 归属先查：值未变化时 UPDATE 的 rowCount 也是 0，不能拿它判断密钥是否存在
    $has = db()->prepare('SELECT id FROM client_keys WHERE id = ? AND user_id = ?');
    $has->execute([$keyId, (int)$u['id']]);
    if (!$has->fetch()) { api_err('密钥不存在或不属于你', 404); }
    db()->prepare('UPDATE client_keys SET quota_limit = ? WHERE id = ? AND user_id = ?')
       ->execute([$limit, $keyId, (int)$u['id']]);
    cache_clear('keys'); // 网关读的是 auth 缓存行，立即失效才能让封顶马上生效
    api_ok(['key_id' => $keyId, 'quota_limit' => $limit]);
}
