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
        // 分段正文随日志行一并清掉（否则成孤儿大文本）
        if (db_has_table('request_payload_parts')) {
            db()->exec('DELETE FROM request_payload_parts');
        }
        $purged = payload_purge_all(); // 同步清空载荷文件，避免孤儿文件
    } else {
        $cutoff = date('Y-m-d H:i:s', strtotime("-{$keep} days"));
        // 先删分段正文（JOIN 待删日志行），再删日志行
        if (db_has_table('request_payload_parts')) {
            db()->prepare(
                'DELETE p FROM request_payload_parts p JOIN request_logs r ON r.id = p.log_id WHERE r.requested_at < ?'
            )->execute([$cutoff]);
        }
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
    // 取值优先级：载荷文件（完整，无上限）→ 库内整段正文 → 分段表（落盘失败降级时超 2MB 的正文）
    $src = 'none';
    $truncated = false;
    $body = null;
    $errorBody = null;
    if (!empty($row['payload_path'])) {
        $d = payload_read((string)$row['payload_path']);
        if ($d !== null) {
            $src = 'file';
            $body = $d['request_body'] ?? null;
            $errorBody = $d['upstream_error'] ?? null;
        } else {
            $src = 'file_missing'; // 文件已被保留期清理：下面回落库内正文
        }
    }
    if ($src !== 'file') {
        $body = $row['request_body'];
        $errorBody = $row['upstream_error'];
        if ($body === null) { $body = payload_parts_read($id, 'request'); }
        if ($errorBody === null) { $errorBody = payload_parts_read($id, 'error'); }
        if ($body !== null || $errorBody !== null) {
            if ($src === 'file_missing') { $src = 'db_fallback'; } else { $src = 'db'; }
            // 仅历史老数据（旧逻辑按 65535 截断写库）会命中；新记录一律完整
            $truncated = mb_strlen((string)$body, 'UTF-8') >= 65535 || mb_strlen((string)$errorBody, 'UTF-8') >= 65535;
        } else {
            $src = 'none';
        }
    }
    api_ok([
        'request_body'  => $body,
        'upstream_error'=> $errorBody,
        'source'        => $src,       // file=载荷文件 / db=老数据或落盘降级 / db_fallback=文件缺失回落 / none=无载荷
        'truncated'     => $truncated, // 仅历史老数据可能为 true（新记录不截断）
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
        // has_payload 三种来源取并集：载荷文件 / 库内整段正文 / 分段表（落盘失败降级且超长时）
        $partsExpr = db_has_table('request_payload_parts')
            ? ' OR EXISTS(SELECT 1 FROM request_payload_parts pp WHERE pp.log_id = r.id)'
            : '';
        $dataStmt = db()->prepare(
            'SELECT r.id, r.client_key_id, r.source_id, r.source_key_id, r.source_key_note,
                    r.model, r.stream, r.status, r.status_code, r.response_ms, r.ttft_ms, r.prompt_chars,
                    r.error_message, r.prompt_tokens, r.completion_tokens, r.cached_tokens, r.cost,
                    -- 质量保障诊断列（docs/MODEL_QUALITY_GUARD_DESIGN.md 12.1）：日志页「诊断」列与提示用
                    r.upstream_model, r.messages_count, r.tools_count, r.tool_calls_count,
                    r.prompt_chars_sent, r.trim_applied, r.trimmed_messages_count, r.attempt_count,
                    r.finish_reason, r.protocol_in, r.protocol_out, r.model_identity_changed,
                    r.identity_change_reason, r.parameter_profile, r.protocol_findings, r.response_state,
                    r.payload_path, r.requested_at, r.recv_at, r.sent_at, r.resp_at, r.created_at,
                    (r.payload_path IS NOT NULL OR (r.request_body IS NOT NULL AND r.request_body <> \'\')' . $partsExpr . ') AS has_payload,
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
        // 载荷记录开关：关闭时列表里没有「查看请求」按钮，前端据此给出说明
        'payload_log' => payload_log_enabled() ? 1 : 0,
        // 载荷落盘降级告警（null=正常）；开关关闭时不提示（没在记录，降级无意义）
        'payload_alert' => payload_log_enabled() ? payload_alert_state() : null,
        'sources' => db()->query('SELECT id, name FROM api_sources ORDER BY priority ASC')->fetchAll(),
        'keys' => db()->query('SELECT id, name FROM client_keys ORDER BY id ASC')->fetchAll(),
    ]);
}
