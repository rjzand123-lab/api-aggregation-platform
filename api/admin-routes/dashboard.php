<?php
/** 仪表盘路由 */
declare(strict_types=1);

require_once __DIR__ . '/../../common/payload-alert.php';
require_once __DIR__ . '/../../common/payload-store.php';

if ($route === 'dashboard') {
    $stats = [
        'sources'   => (int)db()->query('SELECT COUNT(*) FROM api_sources')->fetchColumn(),
        'sources_on' => (int)db()->query('SELECT COUNT(*) FROM api_sources WHERE status = 1')->fetchColumn(),
        'keys'      => (int)db()->query('SELECT COUNT(*) FROM client_keys')->fetchColumn(),
        'users'     => (int)db()->query('SELECT COUNT(*) FROM users')->fetchColumn(),
        'today_ok'  => (int)db()->query("SELECT COUNT(*) FROM request_logs WHERE status = 1 AND created_at >= CURDATE()")->fetchColumn(),
        'today_fail' => (int)db()->query("SELECT COUNT(*) FROM request_logs WHERE status = 0 AND created_at >= CURDATE()")->fetchColumn(),
        'total_ok'  => (int)db()->query('SELECT COUNT(*) FROM request_logs WHERE status = 1')->fetchColumn(),
        // 载荷落盘降级告警（null=正常）；载荷记录关闭时不提示（没在记录，降级无意义）
        'payload_alert' => payload_log_enabled() ? payload_alert_state() : null,
    ];
    $tok = (int)db()->query('SELECT total_tokens FROM usage_totals WHERE id = 1')->fetchColumn();
    $stats['tokens'] = [
        'total' => $tok,
    ];
    // 今日 Token（输入+输出，成功请求；不含缓存重复计数）与今日平均耗时
    $stats['today_tokens'] = (int)db()->query(
        'SELECT COALESCE(SUM(prompt_tokens + completion_tokens),0) FROM request_logs
         WHERE status = 1 AND created_at >= CURDATE()'
    )->fetchColumn();
    $stats['avg_ms'] = (int)round((float)db()->query(
        'SELECT COALESCE(AVG(response_ms),0) FROM request_logs
         WHERE status = 1 AND response_ms > 0 AND created_at >= CURDATE()'
    )->fetchColumn());
    // 近 7 天趋势：成功数 / 失败数 / Token（前端按日期补齐空白天）
    $stats['trend'] = db()->query(
        "SELECT DATE(created_at) AS d,
                SUM(status = 1) AS ok,
                SUM(status = 0) AS fail,
                COALESCE(SUM(CASE WHEN status = 1 THEN prompt_tokens + completion_tokens ELSE 0 END),0) AS tok
         FROM request_logs
         WHERE created_at >= DATE_SUB(CURDATE(), INTERVAL 6 DAY)
         GROUP BY DATE(created_at) ORDER BY d ASC"
    )->fetchAll();
    // 今日模型 Top 6（按请求次数）
    $stats['top_models'] = db()->query(
        "SELECT model, COUNT(*) AS n FROM request_logs
         WHERE created_at >= CURDATE() AND model <> ''
         GROUP BY model ORDER BY n DESC LIMIT 6"
    )->fetchAll();
    $stats['sources_today'] = db()->query(
        "SELECT s.name, SUM(r.status = 1) AS ok_n, SUM(r.status = 0) AS fail_n
         FROM request_logs r JOIN api_sources s ON s.id = r.source_id
         WHERE r.created_at >= CURDATE() GROUP BY s.id ORDER BY ok_n DESC, s.id ASC LIMIT 20"
    )->fetchAll();
    rate_cleanup();
    api_ok($stats);
}
