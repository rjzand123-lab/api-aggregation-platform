<?php
/**
 * 源级冷却（带恢复时刻）：把「这一轮撞坏的源」记住一段时间，到期自动复活。
 *
 * 背景：原实现只在单次请求内用 excludeId 换源，失败状态是请求级的；坏源（429/401/5xx）
 * 下一轮请求仍会被优先选中，反复撞墙。本文件给 api_sources 增加 cooldown_until 状态：
 *   mark   → 写 cooldown_until = NOW() + 秒数（由 proxy-failover.php 在源彻底失败后调用）
 *   active → 判断是否仍在冷却（读缓存，避免每个请求查库；mark/clear 主动失效）
 *   clear  → 成功一次即清除（proxy-failover.php 成功分支调用）
 *
 * 冷却时长策略：
 *   - 上游给 Retry-After → 优先采用（夹紧 1~3600s）
 *   - 限流码 / 5xx → 指数退避 60s → 300s → 900s
 *   - 401/403（凭据失效）→ 固定 1800s（比限流更久，等管理员换 Key）
 * 连续次数存在 Redis 计数器 source_cd_hits:<id>（TTL 1h），成功/清除时归零；
 * 不额外加数据库列的原因：次数只是退避的中间量，冷却的权威状态（到什么时候）已落库，
 * 计数丢失最多让下一次退避回到 60s，宁可短不可长，不会让好源被长期误封。
 */
declare(strict_types=1);

require_once __DIR__ . '/redis.php';
require_once __DIR__ . '/source-cache.php';
require_once __DIR__ . '/settings.php';
require_once __DIR__ . '/rate-limit-codes.php';

/** 退避阶梯：第 1/2/3+ 次失败分别冷却 60/300/900 秒 */
const SOURCE_COOLDOWN_BACKOFF = [60, 300, 900];
/** 401/403 凭据失效冷却时长（秒）：比限流更久，留给管理员换 Key */
const SOURCE_COOLDOWN_AUTH_SECONDS = 1800;
/** Retry-After 上限（秒），防止上游返回离谱值把源封一天 */
const SOURCE_COOLDOWN_MAX_SECONDS = 3600;
/** 负缓存 TTL（秒）：源正常时也缓存 0，避免每个候选都查库 */
const SOURCE_COOLDOWN_CACHE_TTL = 5;

/** 冷却总开关（settings.route_cooldown_enabled，默认开）。进程内缓存，避免每个候选查 settings 表 */
function route_cooldown_enabled(): bool
{
    static $on = null;
    if ($on === null) {
        $on = setting_get('route_cooldown_enabled', '1') === '1';
    }
    return $on;
}

/** Redis 里的连续失败计数；$inc=true 时自增并续期 1h */
function source_cooldown_hits(int $sourceId, bool $inc = false): int
{
    $r = redis();
    if (!$r) {
        return 0;
    }
    try {
        $key = 'source_cd_hits:' . $sourceId;
        if (!$inc) {
            return (int)$r->get($key);
        }
        $n = (int)$r->incr($key);
        if ($n === 1) {
            $r->expire($key, 3600);
        }
        return $n;
    } catch (\Throwable $e) {
        return 0;
    }
}

/** 计算本次冷却秒数：Retry-After 优先，否则按连续失败次数走退避阶梯 */
function source_cooldown_seconds(int $sourceId, int $retryAfter = 0): int
{
    if ($retryAfter > 0) {
        return max(1, min($retryAfter, SOURCE_COOLDOWN_MAX_SECONDS));
    }
    $hits = max(1, source_cooldown_hits($sourceId, true));
    return SOURCE_COOLDOWN_BACKOFF[min($hits, count(SOURCE_COOLDOWN_BACKOFF)) - 1];
}

/** 判断源是否在冷却中（APCu 5s → Redis → DB；mark 会直接覆盖 Redis 键，跨进程即时生效） */
function source_cooldown_active(int $sourceId): bool
{
    if (!route_cooldown_enabled() || $sourceId <= 0) {
        return false;
    }
    $key = 'source_cd:' . $sourceId;
    $now = time();
    if (apcu_avail()) {
        $v = apcu_fetch($key);
        if ($v !== false) {
            return (int)$v > $now;
        }
    }
    $until = 0;
    $r = redis();
    if ($r) {
        try {
            $cached = $r->get($key);
            if ($cached !== false) {
                $until = (int)$cached;
            } else {
                // 缓存未命中：查库并把结果回填（负值也缓存 5s，避免每个候选都打库）
                $until = source_cooldown_from_db($sourceId);
                $ttl = $until > $now ? min($until - $now, SOURCE_COOLDOWN_MAX_SECONDS) : SOURCE_COOLDOWN_CACHE_TTL;
                $r->setex($key, max(1, $ttl), (string)$until);
            }
        } catch (\Throwable $e) {
            $until = source_cooldown_from_db($sourceId);
        }
    } else {
        $until = source_cooldown_from_db($sourceId);
    }
    if (apcu_avail()) {
        try { apcu_store($key, $until, SOURCE_COOLDOWN_CACHE_TTL); } catch (\Throwable $e) {}
    }
    return $until > $now;
}

/** 从库读冷却到期时间戳；无冷却/读失败返回 0 */
function source_cooldown_from_db(int $sourceId): int
{
    try {
        $stmt = db()->prepare('SELECT cooldown_until FROM api_sources WHERE id = ? LIMIT 1');
        $stmt->execute([$sourceId]);
        $v = $stmt->fetchColumn();
    } catch (\Throwable $e) {
        return 0; // 迁移未执行/库异常时不阻断选源
    }
    return ($v === false || $v === null || $v === '') ? 0 : (int)strtotime((string)$v);
}

/** 标记冷却：写 cooldown_until = NOW() + 秒数，并覆盖缓存（跨进程立即生效） */
function source_cooldown_mark(int $sourceId, int $seconds, string $reason): void
{
    if (!route_cooldown_enabled() || $sourceId <= 0 || $seconds <= 0) {
        return;
    }
    $seconds = min($seconds, SOURCE_COOLDOWN_MAX_SECONDS);
    $reason = mb_substr($reason, 0, 120);
    db()->prepare('UPDATE api_sources SET cooldown_until = DATE_ADD(NOW(), INTERVAL ? SECOND), cooldown_reason = ? WHERE id = ?')
        ->execute([$seconds, $reason, $sourceId]);
    $until = time() + $seconds;
    $r = redis();
    if ($r) {
        try { $r->setex('source_cd:' . $sourceId, $seconds, (string)$until); } catch (\Throwable $e) {}
    }
    if (apcu_avail()) {
        try { apcu_store('source_cd:' . $sourceId, $until, min($seconds, SOURCE_COOLDOWN_CACHE_TTL)); } catch (\Throwable $e) {}
    }
}

/** 清除冷却并归零连续失败计数；无冷却且无计数时直接返回（成功热路径零写库） */
function source_cooldown_clear(int $sourceId): void
{
    if ($sourceId <= 0) {
        return;
    }
    $hadHits = source_cooldown_hits($sourceId) > 0;
    if (!$hadHits && !source_cooldown_active($sourceId)) {
        return;
    }
    db()->prepare("UPDATE api_sources SET cooldown_until = NULL, cooldown_reason = '' WHERE id = ?")->execute([$sourceId]);
    $r = redis();
    if ($r) {
        try { $r->del('source_cd:' . $sourceId, 'source_cd_hits:' . $sourceId); } catch (\Throwable $e) {}
    }
    if (apcu_avail()) {
        try { apcu_delete('source_cd:' . $sourceId); } catch (\Throwable $e) {}
    }
}

/**
 * 一次源尝试彻底失败 → 按最终 HTTP 状态决定是否冷却。
 * 只冷却「源的问题」：限流码 / 401 / 403 / 5xx；
 * 400 等请求参数错误、http=0 网络/代理错误不冷却（那是请求或链路问题，冷却源会误伤）。
 * @param array      $source api_sources 行
 * @param array|null $fail   try_source_keys 返回的最后失败结果（含 http/retry_after）
 */
function source_cooldown_on_failure(array $source, ?array $fail): void
{
    if (!route_cooldown_enabled() || $fail === null) {
        return;
    }
    $sid = (int)($source['id'] ?? 0);
    $http = (int)($fail['http'] ?? 0);
    if ($sid <= 0 || $http <= 0) {
        return;
    }
    $retryAfter = (int)($fail['retry_after'] ?? 0);
    if (in_array($http, rate_limit_codes_of($source), true)) {
        // 限流（429/rpm）实测 1~2 分钟即恢复；密钥级冷却已精确到「下一分钟窗口」，
        // 源级只需 ≤60 秒的短冷却即可，不必用 60/300/900 阶梯把整条源锁死几分钟。
        $sec = $retryAfter > 0 ? min($retryAfter, 60) : 60;
        source_cooldown_mark($sid, max(1, $sec), "限流 HTTP {$http}");
        return;
    }
    if ($http === 401 || $http === 403) {
        source_cooldown_mark($sid, SOURCE_COOLDOWN_AUTH_SECONDS, "凭据失效 HTTP {$http}");
        return;
    }
    if ($http >= 500 && $http <= 599) {
        source_cooldown_mark($sid, source_cooldown_seconds($sid, $retryAfter), "上游故障 HTTP {$http}");
    }
}
