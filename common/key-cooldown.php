<?php
/**
 * 上游密钥级冷却（按分钟窗口）：某个 Key 撞上 429（rpm/tpm exhausted）后，
 * 在同一分钟窗口内不再尝试它，避免「一个请求依次拿同一个限流 Key 试一遍」造成无谓的上游调用。
 *
 * 与源级冷却的区别：
 *   - 源级（source-cooldown.php）：整条源全部失败后冷却，决定「还要不要再选这个源」；
 *   - 密钥级（本文件）：单个 Key 命中限流后只跳过它，其它 Key 仍可服务，粒度更细。
 * 状态放 Redis（kcd:<keyId>），TTL 到下一分钟窗口结束（最少 5 秒）。
 * Redis 不可用时直接放行，不阻断转发。
 */
declare(strict_types=1);

require_once __DIR__ . '/redis.php';

/** 距下一分钟窗口的秒数（限流多为按分钟计），夹紧 5..60 */
function key_cd_seconds_to_next_minute(): int
{
    return max(5, 60 - (time() % 60));
}

/** 该密钥是否仍在限流冷却中 */
function key_cooldown_active(int $keyId): bool
{
    if ($keyId <= 0) {
        return false;
    }
    $r = redis();
    if (!$r) {
        return false;
    }
    try {
        return (bool)$r->exists('kcd:' . $keyId);
    } catch (Throwable $e) {
        return false;
    }
}

/**
 * 该密钥还要冷却多少秒（Redis TTL；0 = 没在冷却）。
 * 只发一条 TTL 命令，不做 EXISTS，供「等最早恢复的 key」精确计算使用。
 */
function key_cooldown_remaining(int $keyId): int
{
    if ($keyId <= 0) {
        return 0;
    }
    $r = redis();
    if (!$r) {
        return 0;
    }
    try {
        $ttl = $r->ttl('kcd:' . $keyId);
        return (is_int($ttl) && $ttl > 0) ? $ttl : 0;
    } catch (Throwable $e) {
        return 0;
    }
}

/**
 * 一组密钥里**最早恢复**的那个还要等几秒（0 = 至少一个已可用，不用等）。
 * 全部在冷却时返回最短剩余时间，调用方据此精确 sleep 一次即可，无需轮询。
 * @param int[] $keyIds
 */
function key_cooldown_min_remaining(array $keyIds): int
{
    $min = null;
    foreach ($keyIds as $id) {
        $rem = key_cooldown_remaining((int)$id);
        if ($rem <= 0) {
            return 0; // 这个 key 已可用了
        }
        $min = ($min === null) ? $rem : min($min, $rem);
    }
    return $min ?? 0;
}

/** 标记密钥冷却（默认到下一分钟）；返回本次冷却秒数 */
function key_cooldown_mark(int $keyId, ?int $seconds = null): int
{
    if ($keyId <= 0) {
        return 0;
    }
    $sec = $seconds !== null ? max(1, min(60, $seconds)) : key_cd_seconds_to_next_minute();
    $r = redis();
    if ($r) {
        try { $r->setex('kcd:' . $keyId, $sec, '1'); } catch (Throwable $e) {}
    }
    return $sec;
}

/** 成功一次即解除该密钥冷却 */
function key_cooldown_clear(int $keyId): void
{
    if ($keyId <= 0) {
        return;
    }
    $r = redis();
    if (!$r) {
        return;
    }
    try { $r->del('kcd:' . $keyId); } catch (Throwable $e) {}
}
