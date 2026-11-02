<?php
/**
 * 源权限与模型支持检查
 */
declare(strict_types=1);

// 反代判定（relay_is_relay_source / KEY_TYPE_RELAY）定义在 common/relay.php。
// 必须在这里自行加载：source-perms.php 是权限收口的唯一入口，被 router.php、
// source-selector.php 等多处引入，不能假设调用方已加载过 relay.php
// （否则函数未定义 → 模型列表与聊天选源全线 500，2026-11-02 实际发生过）。
require_once __DIR__ . '/relay.php';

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
    // 反代源与普通源是两个世界，权限隔离必须在这里收口：
    // 模型列表（v1/models.php）、选源（source-selector.php、model-selector.php）、
    // 用户源列表（api/user-routes/source-list.php）全都经过本函数，
    // 只要这里判对，四处行为自动一致，不会出现「列表里看不见但能调用」的漏洞。
    if (relay_is_relay_source($source)) {
        // 反代源只对反代类型密钥开放；null=超级密钥、5=全权限密钥同样放行
        return $keyType === KEY_TYPE_RELAY || $keyType === null || $keyType === 5;
    }
    // 反代类型密钥只走反代源，不允许回流到普通源（否则「选反代就不会用垃圾模型」的承诺失效）
    if ($keyType === KEY_TYPE_RELAY) {
        return false;
    }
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
