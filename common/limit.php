<?php
/**
 * 限流：基于数据库 rate_counters 表的窗口计数
 * 用于：客户端每日限制、API源每分钟限制
 */
declare(strict_types=1);

/**
 * 当前窗口计数 +1（UPSERT），不返回累计值。
 * ON DUPLICATE KEY UPDATE 原子递增，无需后续 SELECT，适合「仅记数不读取」的场景。
 * @param string $ckey   计数键，如 client:1 / source:2
 * @param string $period 窗口标识，如 2026-08-13 / 2026-08-13 10:35
 */
function rate_hit(string $ckey, string $period): void
{
    db()->prepare(
        'INSERT INTO rate_counters (ckey, period, count) VALUES (?, ?, 1)
         ON DUPLICATE KEY UPDATE count = count + 1'
    )->execute([$ckey, $period]);
}

/**
 * 当前窗口计数 +1 并返回累计值。
 * 用于需要立即读取累计次数的场景（如登录失败限速判断）。
 * @param string $ckey   计数键
 * @param string $period 窗口标识
 * @return int 累计次数
 */
function rate_get(string $ckey, string $period): int
{
    db()->prepare(
        'INSERT INTO rate_counters (ckey, period, count) VALUES (?, ?, 1)
         ON DUPLICATE KEY UPDATE count = count + 1'
    )->execute([$ckey, $period]);
    $stmt = db()->prepare('SELECT count FROM rate_counters WHERE ckey = ? AND period = ?');
    $stmt->execute([$ckey, $period]);
    return (int)$stmt->fetchColumn();
}

/** 某客户端当天请求数（APCu 5s → Redis 5s → DB） */
function client_used_today(int $clientId): int
{
    static $procCache = [];
    if (isset($procCache[$clientId])) {
        return $procCache[$clientId];
    }
    $apcuKey = 'daily:' . $clientId;
    // L1: APCu
    if (apcu_avail()) {
        try {
            $v = apcu_fetch($apcuKey);
            if ($v !== false) {
                $procCache[$clientId] = (int)$v;
                return (int)$v;
            }
        } catch (\Throwable $e) {}
    }
    // L2: Redis
    $r = redis();
    $cacheKey = 'daily:' . $clientId;
    if ($r) {
        try {
            $cached = $r->get($cacheKey);
            if ($cached !== false) {
                $procCache[$clientId] = (int)$cached;
                return (int)$cached;
            }
        } catch (\Throwable $e) { /* Redis 异常，降级走 DB */ }
    }
    $period = date('Y-m-d');
    $stmt = db()->prepare('SELECT count FROM rate_counters WHERE ckey = ? AND period = ?');
    $stmt->execute(['client:' . $clientId, $period]);
    $count = (int)$stmt->fetchColumn();
    // 回填 L1 + L2
    if ($r) {
        try { $r->setex($cacheKey, 5, $count); } catch (\Throwable $e) {}
    }
    if (apcu_avail()) {
        try { apcu_store($apcuKey, $count, 5); } catch (\Throwable $e) {}
    }
    $procCache[$clientId] = $count;
    return $count;
}

/** 清理超过30天的旧计数（后台首页可调用） */
function rate_cleanup(): void
{
    $cutoff = date('Y-m-d H:i', strtotime('-30 days'));
    db()->prepare('DELETE FROM rate_counters WHERE period < ?')->execute([$cutoff]);
}
