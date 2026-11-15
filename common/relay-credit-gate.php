<?php
/**
 * 反代账号积分闸门：积分用完的账号不再被请求
 *
 * 需求：某个反代账号积分耗尽后，网关仍然会（随机）请求它一次才失败；
 * 希望「没积分就先别选它，等有积分了再排进轮换」。
 *
 * 判定口径（与后台缓存一致，不额外打上游）：
 *   - 只对支持积分查询的反代协议（Trae / WorkBuddy）生效；
 *   - 用 relay_account_state 里缓存的 credits_remain；
 *   - credits_remain 已知且 <= 0 → 视为不可用，跳过该账号的密钥；
 *   - credits_remain 为 NULL（从未查到过 / 查询失败）→ **照常尝试**，
 *     否则一次查询失败就会把好账号永久拉黑；
 *   - 缓存超过 RELAY_CREDIT_GATE_TTL 秒时同样照常尝试（数据太旧不能当真相）。
 *
 * 恢复路径：relay-cron 每 30 分钟刷新积分、后台「刷新积分」与「一键签到」
 * 也会即时写入，一旦回到正数，下一轮请求自动恢复使用。
 *
 * 关联：common/relay-state.php（缓存读写）、common/proxy-retry.php（调用方）、
 *       common/relay-account-ops.php（账号标识）。
 */
declare(strict_types=1);

require_once __DIR__ . '/redis.php';

/** 缓存多久以内视为可信（秒）；超过则按「未知」处理，避免陈旧 0 永封 */
const RELAY_CREDIT_GATE_TTL = 7200;

/** 该协议是否参与积分闸门（与 relay_account_supported 同一清单，但保持本文件轻量） */
function relay_credit_gate_protocol(string $protocol): bool
{
    return in_array($protocol, ['trae', 'workbuddy'], true);
}

/**
 * 取某源的「账号 → 剩余积分」缓存表。
 * 非反代 / 不支持积分的源返回 null（调用方据此完全跳过闸门，零开销）。
 *
 * @return array<string,float|null>|null account_key => remain
 */
function relay_credit_gate_map(array $source): ?array
{
    $protocol = strtolower(trim((string)($source['protocol'] ?? '')));
    $sid = (int)($source['id'] ?? 0);
    if ($sid <= 0 || !relay_credit_gate_protocol($protocol)) {
        return null;
    }
    $ck = 'relay_gate:' . $sid;
    $r = redis();
    if ($r) {
        try {
            $cached = $r->get($ck);
            if (is_string($cached) && $cached !== '') {
                $map = json_decode($cached, true);
                if (is_array($map)) {
                    return $map;
                }
            }
        } catch (Throwable $e) {
        }
    }
    $map = [];
    try {
        if (db_has_table('relay_account_state')) {
            $stmt = db()->prepare('SELECT account_key, credits_remain, credits_at FROM relay_account_state WHERE source_id = ?');
            $stmt->execute([$sid]);
            $now = time();
            foreach ($stmt->fetchAll() as $row) {
                $at = (int)($row['credits_at'] ?? 0);
                // 太旧的数据不作数：按未知处理（null），让账号仍可被尝试
                $fresh = $at > 0 && ($now - $at) <= RELAY_CREDIT_GATE_TTL;
                $remain = $row['credits_remain'];
                $map[(string)$row['account_key']] = ($fresh && $remain !== null && $remain !== '')
                    ? (float)$remain
                    : null;
            }
        }
    } catch (Throwable $e) {
        return null; // 查询失败：闸门整体失效，退回旧行为（不影响转发）
    }
    if ($r) {
        try {
            $r->setex($ck, 60, json_encode($map, JSON_UNESCAPED_UNICODE));
        } catch (Throwable $e) {
        }
    }
    return $map;
}

/**
 * 该账号的密钥是否应被跳过（积分已知且 <= 0）。
 *
 * @param array<string,float|null>|null $map relay_credit_gate_map() 的结果
 */
function relay_credit_gate_blocked(?array $map, string $protocol, string $plain): bool
{
    if ($map === null || !relay_credit_gate_protocol($protocol) || $map === []) {
        return false;
    }
    require_once __DIR__ . '/relay-account-ops.php';
    $key = relay_account_key($protocol, $plain);
    if ($key === '' || !array_key_exists($key, $map)) {
        return false;
    }
    $remain = $map[$key];
    return $remain !== null && $remain <= 0;
}

/** 上游错误体是否表示「积分/额度已用完」（命中即把该账号缓存成 0） */
function relay_upstream_credit_exhausted(string $body): bool
{
    if ($body === '') {
        return false;
    }
    $b = mb_strtolower($body);
    foreach ([
        'credits exhausted', 'credit exhausted', 'credit not enough',
        'quota exhausted', 'quota exceeded', 'insufficient credit',
        // Trae 的额度用尽文案是 "Your requests have exceeded the quota."（语序与 quota exceeded 不同，
        // 旧列表漏匹配 → 账号从不被标记，实测 91 次反复撞同一批已耗尽账号）；4008 为其错误码。
        'exceeded the quota', '"4008"',
        '"14018"', '14018',
        '积分不足', '额度不足', '额度已用完', '余额不足', '积分已用完',
    ] as $needle) {
        if (str_contains($b, $needle)) {
            return true;
        }
    }
    return false;
}

/**
 * 把某账号标记为「积分已用完」（写缓存态，下一轮请求直接跳过）。
 * 只在能确定账号身份时写入，失败静默（不影响本次请求结果）。
 */
function relay_credit_gate_mark_empty(array $source, string $plain, string $reason): void
{
    $protocol = strtolower(trim((string)($source['protocol'] ?? '')));
    $sid = (int)($source['id'] ?? 0);
    if ($sid <= 0 || !relay_credit_gate_protocol($protocol) || $plain === '') {
        return;
    }
    try {
        require_once __DIR__ . '/relay-account-ops.php';
        require_once __DIR__ . '/relay-state.php';
        $key = relay_account_key($protocol, $plain);
        if ($key === '') {
            return;
        }
        relay_state_upsert($sid, $key, [
            'credits_remain' => 0,
            'credits_at'     => time(),
            'credits_error'  => mb_substr('上游拒绝：' . $reason, 0, 255),
        ]);
        $r = redis();
        if ($r) {
            try {
                $r->del('relay_gate:' . $sid);
            } catch (Throwable $e) {
            }
        }
    } catch (Throwable $e) {
        // 旁路记录失败不影响转发结论
    }
}