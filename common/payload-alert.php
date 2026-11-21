<?php
/**
 * 载荷落盘降级告警
 *
 * 职责：载荷写文件失败时记录降级状态（供后台横幅提醒 + error_log 留痕）；
 *      载荷重新落盘成功时自动清除状态 → 无需人工干预即自动恢复写文件。
 *
 * 状态存放：settings 表 skey = payload_degraded，值为 JSON
 *          {"since":"首次降级时间","last":"最近一次降级时间","count":失败次数,"reason":"失败原因"}
 *          存库而非存文件：载荷目录/磁盘出问题时文件同样写不进去，用数据库才留得住这条告警。
 *
 * 关联文件：
 *   - common/payload-store.php            载荷落盘（本文件服务其失败/恢复两条路径）
 *   - common/proxy-logger.php             调用方
 *   - api/admin-routes/logs.php           后台日志页读取并展示横幅
 *   - api/admin-routes/dashboard.php      概览页读取并展示横幅
 */
declare(strict_types=1);

require_once __DIR__ . '/settings.php';

/** settings 键名（单一来源） */
function payload_alert_key(): string
{
    return 'payload_degraded';
}

/** 降级重试写入间隔（秒）：失败路径很热，节流避免每条失败都写库 */
function payload_alert_throttle(): int
{
    return 60;
}

/**
 * 读取当前降级状态。
 * @return array{since: string, last: string, count: int, reason: string}|null 正常状态返回 null
 */
function payload_alert_state(): ?array
{
    $raw = setting_get(payload_alert_key(), '');
    if ($raw === '') {
        return null;
    }
    $d = json_decode($raw, true);
    if (!is_array($d)) {
        return ['since' => '', 'last' => '', 'count' => 0, 'reason' => $raw];
    }
    return [
        'since'  => (string)($d['since'] ?? ''),
        'last'   => (string)($d['last'] ?? ''),
        'count'  => (int)($d['count'] ?? 0),
        'reason' => (string)($d['reason'] ?? ''),
    ];
}

/**
 * 标记一次载荷落盘失败（节流写入；首次降级额外写 error_log 留痕）。
 */
function payload_alert_mark(string $reason): void
{
    $now = date('Y-m-d H:i:s');
    $cur = payload_alert_state();
    if ($cur !== null && $cur['last'] !== '') {
        $lastTs = (int)strtotime($cur['last']);
        if ($lastTs > 0 && (time() - $lastTs) < payload_alert_throttle()) {
            return; // 节流窗口内：状态已记过，不重复写库
        }
    }
    $state = [
        'since'  => $cur['since'] ?? $now,
        'last'   => $now,
        'count'  => ($cur['count'] ?? 0) + 1,
        'reason' => mb_substr($reason, 0, 300, 'UTF-8'),
    ];
    setting_put(payload_alert_key(), (string)json_encode($state, JSON_UNESCAPED_UNICODE));
    if ($cur === null) {
        error_log('[payload] 载荷落盘降级：正文回落到数据库（超长自动分段，不截断）。原因：' . $state['reason']);
    }
}

/**
 * 载荷重新落盘成功 → 清除降级状态（自动恢复写文件，无需人工操作）。
 * 正常状态下只多一条 settings 主键查询，不产生写入。
 */
function payload_alert_clear(): void
{
    $cur = payload_alert_state();
    if ($cur === null) {
        return;
    }
    setting_put(payload_alert_key(), '');
    error_log('[payload] 载荷落盘已恢复，正文重新写入 runtime/logs/payload/（降级持续自 ' . ($cur['since'] ?: '?') . '，失败 ' . $cur['count'] . ' 次）');
}
