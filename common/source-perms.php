<?php
/**
 * 源权限与模型支持检查
 */
declare(strict_types=1);

function source_belongs_to_user(?int $userId, array $source): bool
{
    $suid = $source['user_id'] ?? null;
    if ($suid === null || $suid === '') {
        return true;
    }
    return $userId !== null && (int)$suid === $userId;
}

function source_allowed_for(?int $keyType, array $source): bool
{
    return key_type_allows_tier($keyType, (int)($source['tier'] ?? 0));
}

function source_route_allowed(?int $keyType, array $source, ?int $userId): bool
{
    $suid = $source['user_id'] ?? null;
    if ($suid !== null && $suid !== '' && $userId !== null && (int)$suid === $userId) {
        return true;
    }
    return source_allowed_for($keyType, $source);
}

function source_supports(array $source, string $model): bool
{
    $models = json_decode((string)($source['models'] ?? ''), true);
    if (!is_array($models) || in_array('*', $models, true)) {
        return true;
    }
    return in_array($model, $models, true);
}
