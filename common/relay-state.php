<?php
/**
 * 反代账号状态读写（relay_account_state 表）
 *
 * 一行 = 一个（反代源, 账号）组合，存两件事：
 *   1. 签到计划：是否开启、随机时间窗口、下次/上次签到结果
 *   2. 积分缓存：剩余/总额/已用/比例 + 缓存时间 + 最近错误
 *
 * 账号标识 account_key 取凭据里的稳定 ID（Trae userId / WorkBuddy uid），
 * 因为源保存时会重建 source_keys 行，key id 不能当身份。
 *
 * 关联：common/migrate-relay.php（建表）、common/relay-schedule.php（时间计算）、
 *       common/relay-cron.php（定时刷新）、api/admin-routes/relay-sources.php（列表投影）。
 */
declare(strict_types=1);

require_once __DIR__ . '/relay-schedule.php';

/** 状态行默认值（数据库无行时使用） */
function relay_state_defaults(): array
{
    return [
        'account_key'         => '',
        'protocol'            => '',
        'checkin_enabled'     => 0,
        'checkin_start'       => '00:00',
        'checkin_end'         => '23:59',
        'next_checkin_at'     => null,
        'last_checkin_date'   => null,
        'last_checkin_at'     => null,
        'last_checkin_state'  => '',
        'last_checkin_msg'    => '',
        'credits_remain'      => null,
        'credits_total'       => null,
        'credits_consumed'    => null,
        'credits_ratio'       => null,
        'credits_at'          => null,
        'credits_error'       => '',
    ];
}

/** 允许写入的列（白名单，杜绝外部键名拼进 SQL） */
function relay_state_columns(): array
{
    return ['protocol', 'checkin_enabled', 'checkin_start', 'checkin_end', 'next_checkin_at',
        'last_checkin_date', 'last_checkin_at', 'last_checkin_state', 'last_checkin_msg',
        'credits_remain', 'credits_total', 'credits_consumed', 'credits_ratio', 'credits_at', 'credits_error'];
}

/** DB 行 → 统一结构（数值列转 float/int，便于前端直接渲染） */
function relay_state_row(array $row): array
{
    $out = relay_state_defaults();
    foreach ($out as $k => $_) {
        if (array_key_exists($k, $row)) {
            $out[$k] = $row[$k];
        }
    }
    foreach (['checkin_enabled', 'next_checkin_at', 'last_checkin_at', 'credits_at'] as $k) {
        $out[$k] = $out[$k] === null ? null : (int)$out[$k];
    }
    foreach (['credits_remain', 'credits_total', 'credits_consumed', 'credits_ratio'] as $k) {
        $out[$k] = ($out[$k] === null || $out[$k] === '') ? null : (float)$out[$k];
    }
    return $out;
}

/** 积分缓存的对外投影：反代列表页与源编辑弹窗共用同一份字段口径 */
function relay_state_credits(array $st): array
{
    return [
        'remain'   => $st['credits_remain'],
        'total'    => $st['credits_total'],
        'consumed' => $st['credits_consumed'],
        'ratio'    => $st['credits_ratio'],
        'at'       => $st['credits_at'],
        'error'    => (string)$st['credits_error'],
    ];
}

/** 全部状态：[source_id][account_key] => 状态行 */
function relay_state_all(): array
{
    $out = [];
    if (!db_has_table('relay_account_state')) {
        return $out;
    }
    foreach (db()->query('SELECT * FROM relay_account_state')->fetchAll() as $row) {
        $out[(int)$row['source_id']][(string)$row['account_key']] = relay_state_row($row);
    }
    return $out;
}

/** 取单个账号状态；不存在返回默认值 */
function relay_state_get(int $sourceId, string $accountKey): array
{
    if ($sourceId <= 0 || $accountKey === '' || !db_has_table('relay_account_state')) {
        return relay_state_defaults();
    }
    $stmt = db()->prepare('SELECT * FROM relay_account_state WHERE source_id = ? AND account_key = ?');
    $stmt->execute([$sourceId, $accountKey]);
    $row = $stmt->fetch();
    return $row ? relay_state_row($row) : relay_state_defaults();
}

/**
 * 写入/更新状态（只写白名单列，键名来自代码常量）。
 * @param array<string,mixed> $fields 列名 => 值
 */
function relay_state_upsert(int $sourceId, string $accountKey, array $fields): void
{
    if ($sourceId <= 0 || $accountKey === '' || !$fields || !db_has_table('relay_account_state')) {
        return;
    }
    $cols = [];
    $vals = [];
    foreach (relay_state_columns() as $col) {
        if (array_key_exists($col, $fields)) {
            $cols[] = $col;
            $vals[] = $fields[$col];
        }
    }
    if ($cols === []) {
        return;
    }
    $place = implode(', ', array_fill(0, count($cols), '?'));
    $updates = implode(', ', array_map(static fn(string $c): string => "`$c` = VALUES(`$c`)", $cols));
    $sql = 'INSERT INTO relay_account_state (source_id, account_key, ' . implode(', ', $cols) . ') '
        . 'VALUES (?, ?, ' . $place . ') ON DUPLICATE KEY UPDATE ' . $updates;
    db()->prepare($sql)->execute(array_merge([$sourceId, $accountKey], $vals));
}

/** 保存签到计划；开启时同时写入下一次随机时间 */
function relay_state_set_checkin(int $sourceId, string $accountKey, bool $enabled, string $start, string $end, ?int $next): void
{
    relay_state_upsert($sourceId, $accountKey, [
        'checkin_enabled' => $enabled ? 1 : 0,
        'checkin_start'   => $start,
        'checkin_end'     => $end,
        'next_checkin_at' => $enabled ? $next : null,
    ]);
}

/** 缓存积分结果（失败时只写错误，不覆盖上一次成功的数值） */
function relay_state_save_credits(int $sourceId, string $accountKey, array $credits, string $error = ''): void
{
    $fields = ['credits_at' => time(), 'credits_error' => mb_substr($error, 0, 255)];
    if ($error === '') {
        foreach (['remain' => 'credits_remain', 'total' => 'credits_total',
            'consumed' => 'credits_consumed', 'ratio' => 'credits_ratio'] as $src => $col) {
            $fields[$col] = $credits[$src] ?? null;
        }
    }
    relay_state_upsert($sourceId, $accountKey, $fields);
}

/** 记录一次签到结果，并写入下一次时间 */
function relay_state_save_checkin(int $sourceId, string $accountKey, string $state, string $msg, ?int $next): void
{
    $terminal = in_array($state, ['claimed', 'already', 'unsupported', 'disabled'], true);
    relay_state_upsert($sourceId, $accountKey, [
        'last_checkin_state' => mb_substr($state, 0, 16),
        'last_checkin_msg'   => mb_substr($msg, 0, 255),
        'last_checkin_at'    => time(),
        'last_checkin_date'  => $terminal ? relay_schedule_today(time()) : null,
        'next_checkin_at'    => $next,
    ]);
}
