<?php
/**
 * 反代账号状态路由（管理员）：签到计划保存 + 积分立即刷新 + 一键签到全部账号
 *
 * 后台「反代渠道」页每行账号直接展示积分缓存（由 cron 定时刷新），这里提供三个
 * 手动操作：改自动签到的时间窗口、立即刷新一次积分（不等待缓存过期）、
 * 给该渠道下所有已保存账号各签一次到（并顺手刷新积分，见 relay_checkin_all）。
 *
 * 安全：POST + 管理员会话（api/admin.php 统一校验）+ CSRF；账号必须属于该源，
 *       否则 404，避免拿任意 source_id/account_key 组合去写别人的状态行。
 *
 * 关联：common/relay-state.php、common/relay-account-ops.php、common/relay-account.php（标签）、
 *       common/relay-schedule.php、api/admin-routes/relay-sources.php（列表投影）。
 */
declare(strict_types=1);

require_once __DIR__ . '/../../common/relay-state.php';
require_once __DIR__ . '/../../common/relay-account-ops.php';
require_once __DIR__ . '/../../common/relay-account.php';
require_once __DIR__ . '/../../common/relay.php';

/** 校验账号属于该源，返回账号信息；不属于返回 null */
function relay_account_find(int $sourceId, string $accountKey): ?array
{
    $stmt = db()->prepare('SELECT protocol FROM api_sources WHERE id = ?');
    $stmt->execute([$sourceId]);
    $protocol = (string)$stmt->fetchColumn();
    if ($protocol === '' || !relay_account_supported($protocol)) {
        return null;
    }
    foreach (relay_account_keys($sourceId, $protocol) as $acc) {
        if ($acc['account_key'] === $accountKey) {
            return $acc + ['protocol' => $protocol];
        }
    }
    return null;
}

if ($route === 'relay_checkin_save') {
    api_csrf();
    if ($method !== 'POST') {
        api_err('仅支持 POST', 405);
    }
    $b = api_body();
    $sourceId = (int)($b['source_id'] ?? 0);
    $accountKey = trim((string)($b['account_key'] ?? ''));
    $acc = relay_account_find($sourceId, $accountKey);
    if ($acc === null) {
        api_err('账号不存在或该渠道不支持签到', 404);
    }
    $enabled = !empty($b['enabled']);
    $start = relay_schedule_time_norm((string)($b['start'] ?? ''));
    $end = relay_schedule_time_norm((string)($b['end'] ?? ''));
    if ($start === '' || $end === '' || relay_schedule_window($start, $end) === null) {
        api_err('时间范围不合法：需为 HH:MM，且结束时间晚于开始时间（暂不支持跨零点）');
    }
    $next = $enabled ? relay_schedule_next(time(), $start, $end) : null;
    relay_state_set_checkin($sourceId, $accountKey, $enabled, $start, $end, $next);
    api_ok([
        'enabled'         => $enabled,
        'start'           => $start,
        'end'             => $end,
        'next_checkin_at' => $next,
        'message'         => $enabled ? '已开启自动签到：每天在窗口内随机时间签到一次' : '已关闭自动签到',
    ]);
}

if ($route === 'relay_credits_refresh') {
    api_csrf();
    if ($method !== 'POST') {
        api_err('仅支持 POST', 405);
    }
    $b = api_body();
    $sourceId = (int)($b['source_id'] ?? 0);
    $accountKey = trim((string)($b['account_key'] ?? ''));
    $acc = relay_account_find($sourceId, $accountKey);
    if ($acc === null) {
        api_err('账号不存在或该渠道不支持积分查询', 404);
    }
    $r = relay_account_credits((string)$acc['protocol'], (string)$acc['plain']);
    relay_state_save_credits($sourceId, $accountKey, $r, $r['ok'] ? '' : (string)$r['error']);
    if (!$r['ok']) {
        api_err('刷新失败：' . $r['error'], 400);
    }
    api_ok([
        'remain'   => $r['remain'],
        'total'    => $r['total'],
        'consumed' => $r['consumed'],
        'ratio'    => $r['ratio'],
        'message'  => $r['message'] !== '' ? $r['message'] : '积分已刷新',
    ]);
}

/**
 * 一键签到：给该渠道下所有「已保存」账号各签一次，并顺手刷新积分缓存。
 * 与 cron 同一口径：同一账号配了多把密钥只签一次；结算后按窗口排下一次，
 * 失败则 30 分钟后重试（仍在当天窗口内时）。
 */
if ($route === 'relay_checkin_all') {
    api_csrf();
    if ($method !== 'POST') {
        api_err('仅支持 POST', 405);
    }
    $b = api_body();
    $sourceId = (int)($b['source_id'] ?? 0);
    $stmt = db()->prepare('SELECT protocol FROM api_sources WHERE id = ? AND user_id IS NULL');
    $stmt->execute([$sourceId]);
    $protocol = (string)$stmt->fetchColumn();
    if ($protocol === '' || !relay_account_supported($protocol)) {
        api_err('该渠道暂不支持签到', 404);
    }
    $accounts = relay_account_keys($sourceId, $protocol);
    if (!$accounts) {
        api_err('该渠道还没有已保存的启用账号', 400);
    }
    $now = time();
    $items = [];
    $sum = ['claimed' => 0, 'already' => 0, 'failed' => 0, 'unsupported' => 0];
    $seen = [];
    foreach ($accounts as $acc) {
        $key = (string)$acc['account_key'];
        // 同一账号可能配了多把密钥（主/备）：只签一次，避免重复请求与重复耗额度
        if (isset($seen[$key])) {
            continue;
        }
        $seen[$key] = true;
        $state = relay_state_get($sourceId, $key);
        $r = relay_account_checkin($protocol, (string)$acc['plain']);
        $settled = in_array($r['state'], ['claimed', 'already', 'unsupported', 'disabled'], true);
        $next = $settled
            ? relay_schedule_next($now + 86400, (string)$state['checkin_start'], (string)$state['checkin_end'])
            : relay_schedule_retry($now, (string)$state['checkin_start'], (string)$state['checkin_end']);
        relay_state_save_checkin($sourceId, $key, (string)$r['state'], (string)$r['message'], $next);
        // 签到后顺手刷新积分，让「账号旁边」的数字当场更新；积分失败不影响签到结论
        $cr = relay_account_credits($protocol, (string)$acc['plain']);
        relay_state_save_credits($sourceId, $key, $cr, $cr['ok'] ? '' : (string)$cr['error']);
        $items[] = [
            'account_key' => $key,
            'account'     => relay_account_label($protocol, (string)$acc['plain']),
            'state'       => (string)$r['state'],
            'message'     => (string)$r['message'],
            'next_at'     => $next,
            'credits'     => $cr['ok']
                ? ['remain' => $cr['remain'], 'total' => $cr['total'], 'consumed' => $cr['consumed'],
                    'ratio' => $cr['ratio'], 'at' => time(), 'error' => '']
                : ['remain' => null, 'total' => null, 'consumed' => null,
                    'ratio' => null, 'at' => time(), 'error' => (string)$cr['error']],
        ];
        if ((string)$r['state'] === 'claimed') {
            $sum['claimed']++;
        } elseif ((string)$r['state'] === 'already') {
            $sum['already']++;
        } elseif (in_array((string)$r['state'], ['unsupported', 'disabled'], true)) {
            $sum['unsupported']++;
        } else {
            $sum['failed']++;
        }
    }
    api_ok([
        'items'   => $items,
        'summary' => $sum,
        'message' => sprintf('已处理 %d 个账号：签到成功 %d、今日已签 %d、失败 %d',
            count($items), $sum['claimed'], $sum['already'], $sum['failed']),
    ]);
}

api_err('未知接口', 404);
