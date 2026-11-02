<?php
/**
 * 多级缓存：APCu（L1 进程内存） + Redis（L2 共享内存） + DB（回退）
 * L1 APCu：~0.01ms，单进程可见，TTL 5~10s
 * L2 Redis：~0.1ms，跨进程共享，TTL 30~60s
 * DB：~0.5ms/次，最终一致性来源
 */
declare(strict_types=1);

/** APCu 是否可用（FPM 模式下生效） */
function apcu_avail(): bool
{
    return function_exists('apcu_fetch') && ini_get('apc.enabled');
}

/** Redis 单例连接（懒加载，失败返回 null） */
function redis(): ?Redis
{
    static $redis = null;
    static $tried = false;
    if ($tried && $redis === null) {
        return null; // 已尝试过且失败，不再重试
    }
    if ($redis !== null) {
        return $redis;
    }
    $tried = true;
    if (!class_exists('Redis')) {
        return null;
    }
    try {
        // Redis 连接地址与前缀统一走 config.php（redis 段），做备份站/多实例时改配置即可隔离
        // （前缀不同 → 缓存 key 空间独立，避免互相污染如 sources_enabled 串站）
        $cfg = $GLOBALS['config']['redis'] ?? [];
        $rHost = (string)($cfg['host'] ?? '127.0.0.1');
        $rPort = (int)($cfg['port'] ?? 6379);
        $rPref = (string)($cfg['prefix'] ?? 'aiapi:');
        $redis = new Redis();
        $redis->connect($rHost, $rPort, 1.0); // 1秒连接超时
        $redis->setOption(Redis::OPT_PREFIX, $rPref);
        return $redis;
    } catch (Throwable $e) {
        $redis = null;
        return null;
    }
}

/**
 * 清除 API 热路径缓存（管理端/用户端写操作后调用）
 * 同时清除 APCu（本进程）+ Redis（跨进程）
 * @param string $type 'sources'=源变更  'keys'=客户端密钥变更  'all'=全部清除
 */
function cache_clear(string $type = 'all'): void
{
    // 清除 Redis 缓存（跨进程）
    cache_clear_redis($type);
    // 清除 APCu 缓存（本进程立即生效；其他 worker 进程靠短 TTL 自然过期）
    cache_clear_apcu($type);
}

/**
 * 清除 Redis 侧缓存（跨进程共享）
 * @param string $type 'sources'=源变更  'keys'=客户端密钥变更  'all'=全部清除
 */
function cache_clear_redis(string $type): void
{
    $r = redis();
    if (!$r) {
        return;
    }
    try {
        switch ($type) {
            case 'sources':
                $r->del('sources_enabled');
                $it = null;
                do {
                    $keys = $r->scan($it, 'source_keys:*', 100);
                    if ($keys) $r->del(...$keys);
                } while ($it > 0);
                do {
                    $keys = $r->scan($it, 'rate:source:*', 100);
                    if ($keys) $r->del(...$keys);
                } while ($it > 0);
                break;
            case 'keys':
                $r->del('sources_enabled');
                $it = null;
                do {
                    $keys = $r->scan($it, 'auth:*', 100);
                    if ($keys) $r->del(...$keys);
                } while ($it > 0);
                break;
            default: // 'all'
                $r->flushDB();
                break;
        }
    } catch (Throwable $e) {}
}

/**
 * 清除 APCu 侧缓存（本进程立即生效；其他 worker 进程靠短 TTL 自然过期）
 * @param string $type 'sources'=源变更  'keys'=客户端密钥变更  'all'=全部清除
 */
function cache_clear_apcu(string $type): void
{
    if (!apcu_avail()) {
        return;
    }
    try {
        switch ($type) {
            case 'sources':
                apcu_delete('sources_enabled');
                // APCu 不支持 SCAN，用迭代器删除匹配键
                $it = null;
                while (apcu_delete(new APCuIterator('/^source_keys:/', APCU_ITER_KEY, 100, APCU_LIST_ACTIVE, $it)) !== false) {}
                break;
            case 'keys':
                apcu_delete('sources_enabled');
                $it = null;
                while (apcu_delete(new APCuIterator('/^auth:/', APCU_ITER_KEY, 100, APCU_LIST_ACTIVE, $it)) !== false) {}
                break;
            default: // 'all'
                apcu_clear_cache();
                break;
        }
    } catch (Throwable $e) {
        // APCu 清除失败不影响业务
    }
}