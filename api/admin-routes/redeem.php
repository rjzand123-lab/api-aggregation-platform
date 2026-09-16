<?php
/**
 * 后台卡密路由：批量生成、列表查询、作废
 * 卡密明文入库（管理员需能反复查看分发），故只按前缀 RDM- 区分用途，不做哈希。
 */
declare(strict_types=1);

require_once __DIR__ . '/../../common/billing.php';
require_once __DIR__ . '/../../common/redeem.php';

if ($route === 'redeem_create') {
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $b = api_body();
    $amount = round((float)($b['amount'] ?? 0), 2);
    $count = (int)($b['count'] ?? 1);
    $kind = (int)($b['kind'] ?? 0) === 1 ? 1 : 0;
    if ($amount <= 0 || $amount > 100000) { api_err('面额须为 0 至 10 万之间的数字（元）'); }
    if ($count < 1 || $count > 200) { api_err('单次最多生成 200 张'); }
    $batch = date('ymdHis') . '-' . bin2hex(random_bytes(2));
    $stmt = db()->prepare('INSERT INTO redeem_codes (code, amount, kind, batch_no, created_by) VALUES (?,?,?,?,?)');
    $codes = [];
    $tries = 0;
    while (count($codes) < $count && $tries < $count * 3) {
        $tries++;
        $code = redeem_new_code();
        try {
            // uk_code 唯一索引兜底：极小概率撞码则换一枚重生成
            $stmt->execute([$code, $amount, $kind, $batch, billing_operator()]);
        } catch (\PDOException $e) {
            if ($e->getCode() === '23000') { continue; } // 撞码重试
            throw $e;
        }
        $codes[] = $code;
    }
    if ($codes === []) { api_err('生成失败，请重试', 500); }
    api_ok(['batch_no' => $batch, 'amount' => $amount, 'kind' => $kind, 'count' => count($codes), 'codes' => $codes]);
}

if ($route === 'redeem_list') {
    $page = max(1, (int)($_GET['page'] ?? 1));
    $per = 50;
    $where = [];
    $params = [];
    $status = (int)($_GET['status'] ?? -1);
    if ($status === 0 || $status === 1 || $status === 2) { $where[] = 'c.status = ?'; $params[] = $status; }
    $batch = trim((string)($_GET['batch'] ?? ''));
    if ($batch !== '') { $where[] = 'c.batch_no = ?'; $params[] = $batch; }
    $whereSql = $where ? 'WHERE ' . implode(' AND ', $where) : '';
    $cnt = db()->prepare("SELECT COUNT(*) FROM redeem_codes c {$whereSql}");
    $cnt->execute($params);
    $total = (int)$cnt->fetchColumn();
    $pages = max(1, (int)ceil($total / $per));
    $page = min($page, $pages);
    $stmt = db()->prepare(
        "SELECT c.*, u.username AS used_by_name FROM redeem_codes c
         LEFT JOIN users u ON u.id = c.used_by {$whereSql} ORDER BY c.id DESC LIMIT {$per} OFFSET " . (($page - 1) * $per)
    );
    $stmt->execute($params);
    $rows = $stmt->fetchAll();
    foreach ($rows as &$r) {
        $r['amount'] = (float)$r['amount'];
        $r['status'] = (int)$r['status'];
        $r['kind'] = (int)$r['kind'];
    }
    unset($r);
    $stat = db()->query(
        'SELECT status, COUNT(*) AS n, SUM(amount) AS s FROM redeem_codes GROUP BY status'
    )->fetchAll();
    api_ok(['codes' => $rows, 'total' => $total, 'page' => $page, 'pages' => $pages, 'stat' => $stat]);
}

if ($route === 'redeem_void') {
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $b = api_body();
    $id = (int)($b['id'] ?? 0);
    $batch = trim((string)($b['batch_no'] ?? ''));
    if ($id > 0) {
        $stmt = db()->prepare('UPDATE redeem_codes SET status = 2 WHERE id = ? AND status = 0');
        $stmt->execute([$id]);
    } elseif ($batch !== '') {
        $stmt = db()->prepare('UPDATE redeem_codes SET status = 2 WHERE batch_no = ? AND status = 0');
        $stmt->execute([$batch]);
    } else {
        api_err('请指定卡密 ID 或批次号');
    }
    api_ok(['voided' => $stmt->rowCount()]);
}
