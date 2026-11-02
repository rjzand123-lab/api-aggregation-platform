<?php
/** 仪表盘路由 */
declare(strict_types=1);

require_once __DIR__ . '/../../common/payload-alert.php';

if ($route === 'dashboard') {
    $stats = [
        'sources'   => (int)db()->query('SELECT COUNT(*) FROM api_sources')->fetchColumn(),
        'sources_on' => (int)db()->query('SELECT COUNT(*) FROM api_sources WHERE status = 1')->fetchColumn(),
        'keys'      => (int)db()->query('SELECT COUNT(*) FROM client_keys')->fetchColumn(),
        'users'     => (int)db()->query('SELECT COUNT(*) FROM users')->fetchColumn(),
        'today_ok'  => (int)db()->query("SELECT COUNT(*) FROM request_logs WHERE status = 1 AND created_at >= CURDATE()")->fetchColumn(),
        'today_fail' => (int)db()->query("SELECT COUNT(*) FROM request_logs WHERE status = 0 AND created_at >= CURDATE()")->fetchColumn(),
        'total_ok'  => (int)db()->query('SELECT COUNT(*) FROM request_logs WHERE status = 1')->fetchColumn(),
        'payload_alert' => payload_alert_state(), // 载荷落盘降级告警（null=正常）
    ];
    $tok = (int)db()->query('SELECT total_tokens FROM usage_totals WHERE id = 1')->fetchColumn();
    $stats['tokens'] = [
        'total' => $tok,
    ];
    $stats['sources_today'] = db()->query(
        "SELECT s.name, SUM(r.status = 1) AS ok_n, SUM(r.status = 0) AS fail_n
         FROM request_logs r JOIN api_sources s ON s.id = r.source_id
         WHERE r.created_at >= CURDATE() GROUP BY s.id ORDER BY ok_n DESC, s.id ASC LIMIT 20"
    )->fetchAll();
    rate_cleanup();
    api_ok($stats);
}
