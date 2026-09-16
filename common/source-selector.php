<?php
/**
 * 源选择逻辑（按优先级、密钥类型、档位过滤）
 */
declare(strict_types=1);

require_once __DIR__ . '/source-cache.php';
require_once __DIR__ . '/source-perms.php';
require_once __DIR__ . '/source-ratelimit.php';
require_once __DIR__ . '/source-models.php';

function pick_source(string $model, ?int $keyType = null, ?int $userId = null, ?int $tierHint = null): ?array
{
    foreach (sources_for_user($userId) as $source) {
        if ($tierHint !== null && (int)$source['tier'] !== $tierHint) {
            continue;
        }
        if (!source_route_allowed($keyType, $source, $userId)) {
            continue;
        }
        if (!source_supports($source, $model)) {
            continue;
        }
        if (source_rate_limited((int)$source['id'], $model)) {
            continue;
        }
        return $source;
    }
    return null;
}

function pick_source_after(string $model, int $excludeId, ?int $keyType = null, ?int $userId = null, ?int $tierHint = null): ?array
{
    foreach (sources_for_user($userId) as $source) {
        if ((int)$source['id'] === $excludeId) {
            continue;
        }
        if ($tierHint !== null && (int)$source['tier'] !== $tierHint) {
            continue;
        }
        if (!source_route_allowed($keyType, $source, $userId)) {
            continue;
        }
        if (!source_supports($source, $model)) {
            continue;
        }
        if (source_rate_limited((int)$source['id'], $model)) {
            continue;
        }
        return $source;
    }
    return null;
}

function source_tier_blocked(string $model, ?int $keyType, ?int $userId = null): bool
{
    foreach (sources_for_user($userId) as $source) {
        if (!source_supports($source, $model)) {
            continue;
        }
        if (!source_route_allowed($keyType, $source, $userId)) {
            return true;
        }
    }
    return false;
}

function pick_random_source(?int $keyType, ?int $userId = null, bool $requireVision = false): ?array
{
    $candidates = [];
    foreach (sources_for_user($userId) as $source) {
        if (!source_route_allowed($keyType, $source, $userId)) {
            continue;
        }
        if (source_rate_limited((int)$source['id'], '')) {
            continue;
        }
        if ($requireVision && !source_has_vision($source)) {
            continue;
        }
        $candidates[] = $source;
    }
    
    if (!$candidates) {
        return null;
    }
    
    $source = $candidates[array_rand($candidates)];
    $models = json_decode((string)($source['models'] ?? ''), true);
    $model = null;
    
    if (is_array($models) && $models !== ['*']) {
        $real = array_values(array_filter($models, static fn($m) => (string)$m !== '*'));
        if ($requireVision) {
            $vision = source_vision_models($source);
            if ($vision) {
                $visionReal = array_values(array_intersect($real, $vision));
                if ($visionReal) {
                    $real = $visionReal;
                }
            }
        }
        if ($real) {
            $model = (string)$real[array_rand($real)];
        }
    }
    
    if ($model === null) {
        $model = (string)$source['name'];
    }
    
    return ['source' => $source, 'model' => $model];
}
