<?php
/**
 * 反代账号定时任务：积分缓存刷新 + 到点自动签到
 *
 * 由 scripts/relay-cron.php 每分钟调用一次（crontab -u www）。单次运行最多：
 *   - 刷新 2 个账号的积分（缓存 30 分钟，按最旧优先）
 *   - 执行 3 个到点的签到
 * 上限是为了不把上游打限流、也不让一次 cron 跑太久（FPM 之外仍要考虑网络抖动）。
 *
 * 签到到期判断：checkin_enabled=1 且 next_checkin_at<=now 且 last_checkin_date≠今天。
 * 结果分两类落库：签到成功/今日已签/上游无此活动 → 排到明天随机时刻；
 * 网络或鉴权失败 → 30 分钟后重试（仍在今天窗口内时）。
 *
 * 关联：common/relay-state.php、common/relay-account-ops.php、common/relay-schedule.php。
 */
declare(strict_types=1);

require_once __DIR__ . '/relay-state.php';
require_once __DIR__ . '/relay-account-ops.php';

/** 积分缓存有效期（秒）：后台列表默认展示缓存值，不阻塞页面 */
const RELAY_CREDITS_TTL = 1800;
/** 单次运行最多刷新的积分账号数（避免上游限流） */
const RELAY_CREDITS_PER_RUN = 2;
/** 单次运行最多执行的签到数 */
const RELAY_CHECKIN_PER_RUN = 3;

/**
 * 执行一轮任务，返回统计（便于 cron 日志排查）。
 * @return array{accounts:int,credits:int,credits_failed:int,checkin:int,checkin_failed:int}
 */
function relay_cron_run(): array
{
    $summary = ['accounts' => 0, 'credits' => 0, 'credits_failed' => 0, 'checkin' => 0, 'checkin_failed' => 0];
    if (!db_has_table('relay_account_state')) {
        return $summary;
    }
    $now = time();
    $today = relay_schedule_today($now);
    $sources = db()->query(
        "SELECT id, protocol FROM api_sources
         WHERE user_id IS NULL AND status = 1 AND protocol IN ('trae', 'workbuddy')
         ORDER BY id ASC"
    )->fetchAll();

    $credits = [];
    $checkins = [];
    $seen = [];
    foreach ($sources as $src) {
        $sid = (int)$src['id'];
        $protocol = (string)$src['protocol'];
        foreach (relay_account_keys($sid, $protocol) as $acc) {
            // 同一账号可能配了多把密钥（主/备）：账号维度只处理一次，
            // 否则同一行状态被重复刷新、还把单轮预算吃光导致别的账号轮不到。
            $once = $sid . '|' . $acc['account_key'];
            if (isset($seen[$once])) {
                continue;
            }
            $seen[$once] = true;
            $summary['accounts']++;
            $state = relay_state_get($sid, $acc['account_key']);
            // 首次发现该账号（状态行为空）：默认开启每日自动签到 + 全天随机窗口，
            // 与「一般就是全天随机某个时间签到」的预期一致；不需要可在列表里关掉。
            if ((string)$state['protocol'] === '') {
                $next = relay_schedule_next($now, '00:00', '23:59');
                relay_state_upsert($sid, $acc['account_key'], [
                    'protocol' => $protocol, 'checkin_enabled' => 1,
                    'checkin_start' => '00:00', 'checkin_end' => '23:59', 'next_checkin_at' => $next,
                ]);
                $state = relay_state_get($sid, $acc['account_key']);
            } elseif ((string)$state['protocol'] !== $protocol) {
                relay_state_upsert($sid, $acc['account_key'], ['protocol' => $protocol]);
            }
            $at = (int)($state['credits_at'] ?? 0);
            if ($at <= 0 || $now - $at >= RELAY_CREDITS_TTL) {
                $credits[] = [$sid, $protocol, $acc, $at];
            }
            $next = (int)($state['next_checkin_at'] ?? 0);
            if ((int)$state['checkin_enabled'] === 1 && $next > 0 && $next <= $now
                && (string)($state['last_checkin_date'] ?? '') !== $today) {
                $checkins[] = [$sid, $protocol, $acc, $state];
            }
        }
    }

    usort($credits, static fn(array $a, array $b): int => $a[3] <=> $b[3]);
    foreach (array_slice($credits, 0, RELAY_CREDITS_PER_RUN) as [$sid, $protocol, $acc]) {
        $r = relay_account_credits($protocol, $acc['plain']);
        if ($r['ok']) {
            relay_state_save_credits($sid, $acc['account_key'], $r);
            $summary['credits']++;
        } else {
            relay_state_save_credits($sid, $acc['account_key'], [], (string)$r['error']);
            $summary['credits_failed']++;
        }
    }

    usort($checkins, static fn(array $a, array $b): int => ((int)$a[3]['next_checkin_at']) <=> ((int)$b[3]['next_checkin_at']));
    foreach (array_slice($checkins, 0, RELAY_CHECKIN_PER_RUN) as [$sid, $protocol, $acc, $state]) {
        $r = relay_account_checkin($protocol, $acc['plain']);
        $start = (string)$state['checkin_start'];
        $end = (string)$state['checkin_end'];
        $settled = in_array($r['state'], ['claimed', 'already', 'unsupported', 'disabled'], true);
        // 已了结 → 排到下一个自然日的窗口内随机；失败 → 今天窗口内 30 分钟后重试
        $next = $settled
            ? relay_schedule_next($now + 86400, $start, $end)
            : relay_schedule_retry($now, $start, $end);
        relay_state_save_checkin($sid, $acc['account_key'], $r['state'], $r['message'], $next);
        if ($r['state'] === 'claimed' || $r['state'] === 'already') {
            $summary['checkin']++;
            // 签到可能刚发放积分：立刻刷新一次，让「账号旁边」的数字与
            // 请求侧的积分闸门（common/relay-credit-gate.php）当场恢复
            $cr = relay_account_credits($protocol, (string)$acc['plain']);
            if ($cr['ok']) {
                relay_state_save_credits($sid, $acc['account_key'], $cr);
            }
        } else {
            $summary['checkin_failed']++;
        }
    }
    return $summary;
}
