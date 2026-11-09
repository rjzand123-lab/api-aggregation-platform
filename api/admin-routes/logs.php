<?php
/** 日志管理路由 */
declare(strict_types=1);

require_once __DIR__ . '/../../common/payload-store.php';
require_once __DIR__ . '/../../common/payload-purge.php';
require_once __DIR__ . '/../../common/payload-alert.php';

if ($route === 'logs_purge') {
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    api_csrf();
    $b = api_body();
    $keep = isset($b['keep_days']) ? max(0, (int)$b['keep_days']) : 7;
    if ($keep > 365) { api_err('保留天数不能超过 365'); }
    if ($keep === 0) {
        $n = (int)db()->query('SELECT COUNT(*) FROM request_logs')->fetchColumn();
        db()->exec('DELETE FROM request_logs');
        $purged = payload_purge_all(); // 同步清空载荷文件，避免孤儿文件
    } else {
        $cutoff = date('Y-m-d H:i:s', strtotime("-{$keep} days"));
        $stmt = db()->prepare('DELETE FROM request_logs WHERE requested_at < ?');
        $stmt->execute([$cutoff]);
        $n = $stmt->rowCount();
        $purged = payload_purge_before(date('Y-m-d', strtotime("-{$keep} days"))); // 删该日期之前的载荷目录
    }
    api_ok(['deleted' => $n, 'payload_purged' => $purged]);
}

if ($route === 'log_payload') {
    if ($method !== 'GET') { api_err('仅支持 GET', 405); }
    $id = (int)($_GET['id'] ?? 0);
    if ($id <= 0) { api_err('缺少日志ID'); }
    $st = db()->prepare('SELECT id, payload_path, request_body, upstream_error FROM request_logs WHERE id = ?');
    $st->execute([$id]);
    $row = $st->fetch();
    if (!$row) { api_err('日志不存在', 404); }
    // 优先读载荷文件（完整、未截断）；文件缺失/已清理 → 回落读库（老数据或降级数据，可能被截断）
    $src = 'none';
    $truncated = false;
    if (!empty($row['payload_path'])) {
        $d = payload_read((string)$row['payload_path']);
        if ($d !== null) {
            $src = 'file';
        } else {
            $src = 'file_missing';
        }
    }
    $body = null;
    $errorBody = null;
    if ($src === 'file') {
        $body = $d['request_body'] ?? null;
        $errorBody = $d['upstream_error'] ?? null;
    } elseif ($src !== 'file_missing' || ($row['request_body'] !== null || $row['upstream_error'] !== null)) {
        $body = $row['request_body'];
        $errorBody = $row['upstream_error'];
        if ($src === 'file_missing') { $src = 'db_fallback'; } else { $src = 'db'; }
        $truncated = mb_strlen((string)$body, 'UTF-8') >= 65535 || mb_strlen((string)$errorBody, 'UTF-8') >= 65535;
    }
    api_ok([
        'request_body'  => $body,
        'upstream_error'=> $errorBody,
        'source'        => $src,       // file=载荷文件 / db=老数据 / db_fallback=文件缺失回落 / none=无载荷
        'truncated'     => $truncated, // 仅 db 来源可能为 true（老逻辑 65535 截断）
        'payload_path'  => $row['payload_path'],
    ]);
}

if ($route === 'logs') {
    $page = max(1, (int)($_GET['page'] ?? 1));
    $per = 30;
    $where = [];
    $params = [];
    $fSource = (int)($_GET['source'] ?? 0);
    if ($fSource > 0) { $where[] = 'r.source_id = ?'; $params[] = $fSource; }
    $fStatus = (int)($_GET['status'] ?? -1);
    if ($fStatus === 0 || $fStatus === 1) { $where[] = 'r.status = ?'; $params[] = $fStatus; }
    $fKey = (int)($_GET['key'] ?? 0);
    if ($fKey > 0) { $where[] = 'r.client_key_id = ?'; $params[] = $fKey; }
    $kw = trim((string)($_GET['q'] ?? ''));
    if ($kw !== '') {
        $where[] = "r.model LIKE ? ESCAPE '!'";
        $params[] = '%' . str_replace(['!', '%', '_'], ['!!', '!%', '!_'], $kw) . '%';
    }
    $whereSql = $where ? 'WHERE ' . implode(' AND ', $where) : '';
    $fGroup = (string)($_GET['group'] ?? 'none');
    if (!in_array($fGroup, ['none', '10m', '1h', '1d'], true)) $fGroup = 'none';
    $winSize = ['10m' => 600, '1h' => 3600, '1d' => 86400][$fGroup] ?? 0;
    $idStmt = db()->prepare(
        'SELECT r.id FROM request_logs r' . $whereSql . ' ORDER BY r.id DESC LIMIT 5000'
    );
    $idStmt->execute($params);
    $allIds = $idStmt->fetchAll(PDO::FETCH_COLUMN);
    $total  = count($allIds);
    $pages  = max(1, (int)ceil($total / $per));
    $page   = min($page, $pages);
    $pageIds = array_slice($allIds, ($page - 1) * $per, $per);
    if ($pageIds === []) {
        $pageGroups = [];
    } else {
        $ph = implode(',', array_fill(0, count($pageIds), '?'));
        // 列表只取可查询列（不取 request_body/upstream_error 大文本），载荷在详情页按需读文件
        $dataStmt = db()->prepare(
            'SELECT r.id, r.client_key_id, r.source_id, r.source_key_id, r.source_key_note,
                    r.model, r.stream, r.status, r.status_code, r.response_ms, r.ttft_ms, r.prompt_chars,
                    r.error_message, r.prompt_tokens, r.completion_tokens, r.cached_tokens, r.cost,
                    r.payload_path, r.requested_at, r.recv_at, r.sent_at, r.resp_at, r.created_at,
                    (r.payload_path IS NOT NULL OR (r.request_body IS NOT NULL AND r.request_body <> \'\')) AS has_payload,
                    c.name AS client_name, s.name AS source_name,
                    sk.note AS source_key_note
             FROM request_logs r
             LEFT JOIN client_keys c ON c.id = r.client_key_id
             LEFT JOIN api_sources s ON s.id = r.source_id
             LEFT JOIN source_keys sk ON sk.id = r.source_key_id
             WHERE r.id IN (' . $ph . ')' . $whereSql .
            ' ORDER BY r.id DESC'
        );
        $dataStmt->execute([...$pageIds, ...$params]);
        $rows = $dataStmt->fetchAll();
        $map = [];
        if ($winSize > 0) {
            foreach ($rows as $r) {
                $ts = (int)strtotime((string)$r['created_at']);
                $day = date('Y-m-d', $ts);
                $dayStart = (int)strtotime($day . ' 00:00:00');
                $win = intdiv($ts - $dayStart, $winSize);
                $key = $day . '|' . $win;
                if (isset($map[$key])) {
                    $map[$key]['items'][] = $r;
                } else {
                    $startSec = $dayStart + $win * $winSize;
                    $endSec = min($dayStart + ($win + 1) * $winSize - 1, $dayStart + 86400 - 1);
                    $map[$key] = ['window' => $ts, 'start' => date('Y-m-d H:i', $startSec), 'end' => date('Y-m-d H:i', $endSec), 'items' => [$r]];
                }
            }
            $groups = array_values($map);
            usort($groups, static fn($a, $b) => [$b['window'], $b['items'][0]['id']] <=> [$a['window'], $a['items'][0]['id']]);
        } else {
            $groups = array_map(static fn($r) => [
                'client_key_id' => $r['client_key_id'], 'model' => $r['model'], 'window' => 0,
                'start' => $r['created_at'], 'end' => $r['created_at'], 'items' => [$r],
            ], $rows);
        }
        $total = count($groups);
        $pages = max(1, (int)ceil($total / $per));
        $page = min($page, $pages);
        $offset = ($page - 1) * $per;
        $pageGroups = array_slice($groups, $offset, $per);
    }
    api_ok([
        'groups' => $pageGroups,
        'group' => $fGroup,
        'total' => $total,
        'page' => $page,
        'pages' => $pages,
        'payload_alert' => payload_alert_state(), // 载荷落盘降级告警（null=正常），前端据此渲染横幅
        'sources' => db()->query('SELECT id, name FROM api_sources ORDER BY priority ASC')->fetchAll(),
        'keys' => db()->query('SELECT id, name FROM client_keys ORDER BY id ASC')->fetchAll(),
    ]);
}
