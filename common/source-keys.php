<?php
/**
 * 源密钥管理（APCu 10s → Redis 30s → DB，含冷却恢复）
 */
declare(strict_types=1);

function source_keys_enabled(int $sourceId): array
{
    static $procCache = [];
    if (isset($procCache[$sourceId])) {
        return $procCache[$sourceId];
    }
    
    $cacheKey = 'source_keys:' . $sourceId;
    $apcuKey = 'sk:' . $sourceId;
    
    // L1: APCu
    if (apcu_avail()) {
        $v = apcu_fetch($apcuKey);
        if ($v !== false && is_array($v)) {
            $procCache[$sourceId] = $v;
            return $v;
        }
    }
    
    // L2: Redis
    $r = redis();
    if ($r) {
        try {
            $cached = $r->get($cacheKey);
            if ($cached !== false) {
                $keys = json_decode($cached, true) ?: [];
                recover_cooled_keys($keys, $sourceId, $cacheKey, $r);
                if (apcu_avail()) { try { apcu_store($apcuKey, $keys, 10); } catch (\Throwable $e) {} }
                $procCache[$sourceId] = $keys;
                return $keys;
            }
        } catch (\Throwable $e) {}
    }
    
    // L3: DB
    $stmt = db()->prepare('SELECT * FROM source_keys WHERE source_id = ? AND enabled = 1 ORDER BY id ASC');
    $stmt->execute([$sourceId]);
    $keys = $stmt->fetchAll();
    
    recover_cooled_keys_db($keys);
    
    if ($r) {
        try { $r->setex($cacheKey, 30, json_encode($keys, JSON_UNESCAPED_UNICODE)); } catch (\Throwable $e) {}
    }
    if (apcu_avail()) { try { apcu_store($apcuKey, $keys, 10); } catch (\Throwable $e) {} }
    $procCache[$sourceId] = $keys;
    return $keys;
}

function recover_cooled_keys(array &$keys, int $sourceId, string $cacheKey, $redis): void
{
    $now = time();
    $coolDown = $now - 60;
    $toReset = [];
    
    foreach ($keys as $k) {
        $cf = (int)($k['consecutive_fail'] ?? 0);
        if ($cf > 0) {
            $lastUsed = $k['last_used'] ?? null;
            if ($lastUsed === null || $lastUsed === '' || strtotime((string)$lastUsed) < $coolDown) {
                $toReset[] = (int)$k['id'];
            }
        }
    }
    
    if ($toReset) {
        $ids = implode(',', $toReset);
        db()->prepare("UPDATE source_keys SET consecutive_fail = 0 WHERE id IN ($ids)")->execute();
        foreach ($keys as &$k) {
            if (in_array((int)$k['id'], $toReset, true)) {
                $k['consecutive_fail'] = 0;
            }
        }
        unset($k);
        try { $redis->setex($cacheKey, 30, json_encode($keys, JSON_UNESCAPED_UNICODE)); } catch (\Throwable $e) {}
    }
}

function recover_cooled_keys_db(array &$keys): void
{
    $now = time();
    $coolDown = $now - 60;
    $toReset = [];
    
    foreach ($keys as $k) {
        $cf = (int)($k['consecutive_fail'] ?? 0);
        if ($cf > 0) {
            $lastUsed = $k['last_used'];
            if ($lastUsed === null || $lastUsed === '' || strtotime((string)$lastUsed) < $coolDown) {
                $toReset[] = (int)$k['id'];
            }
        }
    }
    
    if ($toReset) {
        $ids = implode(',', $toReset);
        db()->prepare("UPDATE source_keys SET consecutive_fail = 0 WHERE id IN ($ids)")->execute();
        foreach ($keys as &$k) {
            if (in_array((int)$k['id'], $toReset, true)) {
                $k['consecutive_fail'] = 0;
            }
        }
        unset($k);
    }
}
