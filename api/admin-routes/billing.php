<?php
/**
 * 后台财务路由：余额充值/赠送/扣减、余额流水、密钥消费封顶
 * 需管理员会话（由 api/admin.php 统一校验），写操作一律带 CSRF
 */
declare(strict_types=1);

require_once __DIR__ . '/../../common/billing.php';
require_once __DIR__ . '/../../common/balance-api.php';

if ($route === 'balance_adjust') {
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $b = api_body();
    $uid = (int)($b['uid'] ?? 0);
    $action = (string)($b['action'] ?? '');
    $amount = round((float)($b['amount'] ?? 0), 6);
    if ($uid <= 0) { api_err('用户 ID 无效'); }
    if (!in_array($action, ['recharge', 'grant', 'reduce'], true)) { api_err('操作类型不合法'); }
    if ($amount <= 0 || $amount > 1000000) { api_err('金额须为 0 至 100 万之间的正数（元）'); }
    $uStmt = db()->prepare('SELECT id, username FROM users WHERE id = ?');
    $uStmt->execute([$uid]);
    $target = $uStmt->fetch();
    if (!$target) { api_err('用户不存在', 404); }

    $remark = trim((string)($b['remark'] ?? ''));
    if ($remark === '') {
        $remark = ['recharge' => '后台充值', 'grant' => '后台赠送', 'reduce' => '后台扣减'][$action];
    }
    
    // 处理赠送有效期
    $expireDays = isset($b['expire_days']) ? (int)$b['expire_days'] : 0;
    $meta = [];
    if ($action === 'grant' && $expireDays >= 0) {
        $meta['expire_days'] = $expireDays;
    }
    
    if ($action === 'reduce') {
        billing_apply($uid, -$amount, 'adjust', $remark, billing_operator());
    } else {
        // grant 全额计入赠送额度；recharge 全额计入充值额度（扣费时优先扣赠送）
        billing_credit($uid, $amount, $action === 'grant' ? $amount : 0.0, $action, $remark, billing_operator(), $meta);
    }
    $w = billing_wallet($uid);
    api_ok(['uid' => $uid, 'username' => (string)$target['username'], 'changed' => $amount] + $w);
}

if ($route === 'balance_logs') {
    $page = max(1, (int)($_GET['page'] ?? 1));
    $per = 30;
    $uid = (int)($_GET['uid'] ?? 0);
    $type = (string)($_GET['type'] ?? '');
    $where = [];
    $params = [];
    if ($uid > 0) { $where[] = 'b.user_id = ?'; $params[] = $uid; }
    if ($type !== '') {
        if (!in_array($type, ['recharge', 'grant', 'consume', 'redeem', 'adjust'], true)) { api_err('流水类型不合法'); }
        $where[] = 'b.type = ?';
        $params[] = $type;
    }
    $whereSql = $where ? 'WHERE ' . implode(' AND ', $where) : '';
    $cnt = db()->prepare("SELECT COUNT(*) FROM balance_logs b {$whereSql}");
    $cnt->execute($params);
    $total = (int)$cnt->fetchColumn();
    $pages = max(1, (int)ceil($total / $per));
    $page = min($page, $pages);

    $stmt = db()->prepare(
        "SELECT b.*, u.username, k.name AS key_name, s.name AS source_name
         FROM balance_logs b
         LEFT JOIN users u ON u.id = b.user_id
         LEFT JOIN client_keys k ON k.id = b.client_key_id
         LEFT JOIN api_sources s ON s.id = b.source_id
         {$whereSql} ORDER BY b.id DESC LIMIT {$per} OFFSET " . (($page - 1) * $per)
    );
    $stmt->execute($params);
    $logs = $stmt->fetchAll();
    foreach ($logs as &$l) {
        $l['amount'] = (float)$l['amount'];
        $l['balance_after'] = (float)$l['balance_after'];
        $l['grant_part'] = (float)$l['grant_part'];
    }
    unset($l);
    api_ok(['logs' => $logs, 'total' => $total, 'page' => $page, 'pages' => $pages]);
}

if ($route === 'key_quotas') {
    $uid = (int)($_GET['uid'] ?? 0);
    if ($uid <= 0) { api_err('用户 ID 无效'); }
    $stmt = db()->prepare('SELECT id, name, key_type, quota_limit, quota_used FROM client_keys WHERE user_id = ? ORDER BY id DESC');
    $stmt->execute([$uid]);
    $rows = $stmt->fetchAll();
    foreach ($rows as &$r) {
        $r['quota_limit'] = (float)$r['quota_limit'];
        $r['quota_used'] = (float)$r['quota_used'];
    }
    unset($r);
    api_ok(['keys' => $rows]);
}

if ($route === 'key_quota_set') {
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $b = api_body();
    $keyId = (int)($b['key_id'] ?? 0);
    $limit = round((float)($b['quota_limit'] ?? 0), 6);
    if ($keyId <= 0) { api_err('密钥 ID 无效'); }
    if ($limit < 0 || $limit > 1000000) { api_err('封顶金额须为 0 至 100 万之间的数字（元，0=不限）'); }
    $stmt = db()->prepare('SELECT id, quota_used FROM client_keys WHERE id = ?');
    $stmt->execute([$keyId]);
    $key = $stmt->fetch();
    if (!$key) { api_err('密钥不存在', 404); }
    db()->prepare('UPDATE client_keys SET quota_limit = ? WHERE id = ?')->execute([$limit, $keyId]);
    cache_clear('keys'); // 网关读的是 auth 缓存行，立即失效才能让封顶马上生效
    api_ok(['key_id' => $keyId, 'quota_limit' => $limit, 'quota_used' => (float)$key['quota_used']]);
}
