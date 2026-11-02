<?php
/**
 * 源限流检查（Redis INCR + 60s TTL，降级查库）
 */
declare(strict_types=1);

function source_rate_limited(int $sourceId, string $model): bool
{
    static $procCache = [];
    $k = $sourceId . '|';
    if (isset($procCache[$k])) {
        return $procCache[$k];
    }
    
    $limit = (int)($GLOBALS['config']['limits']['source_minute'] ?? 60);
    $r = redis();
    
    if ($r) {
        try {
            $redisKey = 'rate:source:' . $sourceId;
            $count = $r->incr($redisKey);
            if ($count === 1) {
                $r->expire($redisKey, 60);
            }
            $limited = $count > $limit;
            $procCache[$k] = $limited;
            return $limited;
        } catch (\Throwable $e) {}
    }
    
    // 降级：直查 DB
    $period = date('Y-m-d H:i');
    $stmt = db()->prepare('SELECT count FROM rate_counters WHERE ckey = ? AND period = ?');
    $stmt->execute(['source:' . $sourceId, $period]);
    $used = (int)$stmt->fetchColumn();
    $limited = $used >= $limit;
    $procCache[$k] = $limited;
    return $limited;
}
