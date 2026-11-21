<?php
/**
 * 反代账号签到时间计划（纯计算，不碰数据库）
 *
 * 语义：用户在后台给某个反代账号设置「自动签到 + 时间窗口（默认全天 00:00–23:59）」，
 * 系统每天在窗口内随机挑一个时刻签到一次——不是固定整点，避免同批账号扎堆触发上游风控。
 *
 * 为什么不用 cron 表达式：需求是「每天一次、时刻随机」，cron 只能表达固定时刻；
 * 这里把下一次时间戳算出来存库，由每分钟跑一次的 relay-cron 判断是否到期。
 *
 * 关联：common/relay-state.php（落库）、common/relay-cron.php（执行）、
 *       api/admin-routes/relay-account.php（后台保存时间窗口）。
 */
declare(strict_types=1);

/** 是否为合法 HH:MM（24 小时制） */
function relay_schedule_time_valid(string $v): bool
{
    return preg_match('/^([01]\d|2[0-3]):[0-5]\d$/', $v) === 1;
}

/** 归一为 HH:MM；非法返回空串 */
function relay_schedule_time_norm(string $v): string
{
    $v = trim($v);
    return relay_schedule_time_valid($v) ? $v : '';
}

/**
 * 时间窗口转秒偏移 [start, end]；非法或 end<=start 返回 null。
 * 暂不支持跨零点窗口（如 23:00–01:00）——签到场景没有必要，明确拒绝比悄悄算错好。
 *
 * @return array{0:int,1:int}|null
 */
function relay_schedule_window(string $start, string $end): ?array
{
    $s = relay_schedule_time_norm($start);
    $e = relay_schedule_time_norm($end);
    if ($s === '' || $e === '') {
        return null;
    }
    [$sh, $sm] = array_map('intval', explode(':', $s));
    [$eh, $em] = array_map('intval', explode(':', $e));
    $a = $sh * 3600 + $sm * 60;
    $b = $eh * 3600 + $em * 60;
    return $b > $a ? [$a, $b] : null;
}

/** 今天窗口的 [起, 止] 时间戳（服务器时区，配置为 Asia/Shanghai） */
function relay_schedule_today_range(int $now, array $window): array
{
    $dayStart = (new DateTimeImmutable('@' . $now))
        ->setTimezone(new DateTimeZone(date_default_timezone_get()))
        ->setTime(0, 0, 0)
        ->getTimestamp();
    return [$dayStart + $window[0], $dayStart + $window[1]];
}

/**
 * 下一次签到时间戳：今天窗口内随机（不早于 $from）；今天窗口已过则顺延到明天窗口。
 * 随机用 random_int（CSPRNG），失败时退化为窗口起点，保证一定拿到可用时间。
 */
function relay_schedule_next(int $from, string $start, string $end): int
{
    $window = relay_schedule_window($start, $end) ?? [0, 86340];
    [$lo, $hi] = relay_schedule_today_range($from, $window);
    $now = $from;
    if ($hi <= $now) {
        $lo += 86400;
        $hi += 86400;
        $now = $lo;
    }
    $lo = max($lo, $now);
    if ($hi <= $lo) {
        $hi = $lo + 60;
    }
    try {
        return random_int($lo, $hi);
    } catch (Throwable $e) {
        return $lo;
    }
}

/**
 * 签到失败后的重试时间：30 分钟后仍落在今天窗口内就今天重试，
 * 否则排到明天窗口（避免失败后每 30 分钟无限重试）。
 */
function relay_schedule_retry(int $now, string $start, string $end): int
{
    $retry = $now + 1800;
    $window = relay_schedule_window($start, $end);
    if ($window !== null) {
        [, $hi] = relay_schedule_today_range($now, $window);
        if ($retry < $hi) {
            return $retry;
        }
    }
    return relay_schedule_next($now, $start, $end);
}

/** 当前日期（Y-m-d），用于「今天是否已签」判断 */
function relay_schedule_today(int $now): string
{
    return date('Y-m-d', $now);
}
