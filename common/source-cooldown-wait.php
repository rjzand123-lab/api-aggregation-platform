<?php
/**
 * 冷却期等待查询：选源失败时判断「是不是可用源都在冷却」，供网关返回 429/503 + Retry-After。
 *
 * 背景：源级冷却（source-cooldown.php）会把限流/故障的源暂时移出候选集，选源随即返回 null，
 * 旧行为一律报 503「没有可用的 API 源」，客户端看不出是限流、也不会退避重试。
 * 本文件只读：按与 source-selector.php 相同的过滤口径扫描候选，取仍在冷却中的最长剩余秒数与原因，
 * 让选源失败时能给出准确状态码（限流=429 + Retry-After）而不是笼统的 503。
 * 不修改任何冷却状态；冷却的写入/清除仍在 source-cooldown.php。
 */
declare(strict_types=1);

require_once __DIR__ . '/source-cache.php';
require_once __DIR__ . '/source-perms.php';
require_once __DIR__ . '/source-models.php';
require_once __DIR__ . '/source-cooldown.php';
require_once __DIR__ . '/settings.php';
require_once __DIR__ . '/wait-no-source.php';

/** 指定模型的冷却等待：返回 ['seconds'=>剩余秒, 'reason'=>冷却原因]，无冷却返回 0 秒 */
function cooldown_wait_model(string $model, ?int $keyType, ?int $userId, ?int $tierHint = null): array
{
    return cooldown_wait_scan($model, $keyType, $userId, $tierHint, false);
}

/** auto 模式（不指定模型）的冷却等待：另可按需过滤视觉源 */
function cooldown_wait_any(?int $keyType, ?int $userId, bool $requireVision = false): array
{
    return cooldown_wait_scan(null, $keyType, $userId, null, $requireVision);
}

/**
 * 扫描候选源，返回仍在冷却中的最长剩余秒数。
 * @param string|null $model 为 null 表示 auto 模式（不按模型过滤）
 */
function cooldown_wait_scan(?string $model, ?int $keyType, ?int $userId, ?int $tierHint, bool $requireVision): array
{
    if (!route_cooldown_enabled()) {
        return ['seconds' => 0, 'reason' => ''];
    }
    $best = ['seconds' => 0, 'reason' => ''];
    $now = time();
    foreach (sources_for_user($userId) as $source) {
        if ($tierHint !== null && (int)$source['tier'] !== $tierHint) {
            continue;
        }
        if (!source_route_allowed($keyType, $source, $userId)) {
            continue;
        }
        if ($model !== null && !source_supports($source, $model)) {
            continue;
        }
        if ($requireVision && function_exists('source_has_vision') && !source_has_vision($source)) {
            continue;
        }
        $state = cooldown_state_of((int)$source['id']);
        if ($state === null) {
            continue;
        }
        $sec = $state['until'] - $now;
        if ($sec > $best['seconds']) {
            $best = ['seconds' => $sec, 'reason' => $state['reason']];
        }
    }
    return $best;
}

/**
 * 读取单源仍在生效的冷却状态（到期时间 + 原因）；无冷却/已到期/表未迁移返回 null。
 * 与 source-cooldown.php 的冷却判定同源（api_sources.cooldown_until），但不走它只为选源服务的缓存。
 * @return array{until:int,reason:string}|null
 */
function cooldown_state_of(int $sourceId): ?array
{
    if ($sourceId <= 0) {
        return null;
    }
    try {
        $stmt = db()->prepare('SELECT cooldown_until, cooldown_reason FROM api_sources WHERE id = ? LIMIT 1');
        $stmt->execute([$sourceId]);
        $row = $stmt->fetch(PDO::FETCH_ASSOC);
    } catch (Throwable $e) {
        return null; // 迁移未执行/库异常时不阻断选源
    }
    if (!is_array($row) || $row['cooldown_until'] === null || $row['cooldown_until'] === '') {
        return null;
    }
    $until = (int)strtotime((string)$row['cooldown_until']);
    if ($until <= time()) {
        return null;
    }
    return ['until' => $until, 'reason' => (string)($row['cooldown_reason'] ?? '')];
}

/**
 * 选源失败时的统一错误出口：冷却中则给出 429/503 + Retry-After，否则交给调用方原有文案。
 * @return bool true=已输出错误响应（不会返回）
 */
function cooldown_reject_if_waiting(array $wait): bool
{
    $sec = (int)($wait['seconds'] ?? 0);
    if ($sec <= 0) {
        return false;
    }
    // 流式请求：不结束对话，交给入口等待重试（保持 SSE 连接）
    wait_no_source_throw($sec);
    $reason = trim((string)($wait['reason'] ?? ''));
    $suffix = $reason !== '' ? '（' . $reason . '）' : '';
    header('Retry-After: ' . $sec);
    if (str_contains($reason, '限流')) {
        client_api_error('上游限流中' . $suffix . '，预计 ' . $sec . ' 秒后自动恢复，请稍后重试', 429, 'rate_limited');
    }
    client_api_error('上游源暂时不可用' . $suffix . '，预计 ' . $sec . ' 秒后自动恢复，请稍后重试', 503, 'no_source_available');
}
