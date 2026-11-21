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

/**
 * 当前请求的密钥档位掩码（请求级上下文）。
 * v1/routes.php 认证成功后写入；未写入的旧入口返回 null，回退单档位 key_type 语义。
 * 之所以用请求级上下文：source_route_allowed 被模型列表/选源/备源等十余处调用，
 * 逐层传参改动面过大且易漏；这里收口一次，所有路径自动一致。
 */
function current_key_tier_mask(): ?int
{
    return isset($GLOBALS['KEY_TIER_MASK']) ? (int)$GLOBALS['KEY_TIER_MASK'] : null;
}

function source_allowed_for(?int $keyType, array $source, ?int $tierMask = null): bool
{
    // 反代源与普通源是两个世界，权限隔离必须在这里收口：
    // 模型列表（v1/models.php）、选源（source-selector.php、model-selector.php）、
    // 用户源列表（api/user-routes/source-list.php）全都经过本函数，
    // 只要这里判对，四处行为自动一致，不会出现「列表里看不见但能调用」的漏洞。
    if ($tierMask === null) {
        $tierMask = current_key_tier_mask();
    }
    if (relay_is_relay_source($source)) {
        // 反代源只对反代类型密钥开放；null=超级密钥、5=全权限密钥同样放行
        return $keyType === KEY_TYPE_RELAY || $keyType === null || $keyType === 5;
    }
    // 反代类型密钥同时可调用普通源：按该密钥携带的档位掩码判定（反代 + 若干公共档位可并存）。
    // 掩码为 0 时等价于纯反代密钥，仍不能走普通源。
    if ($keyType === KEY_TYPE_RELAY) {
        return $tierMask !== null && key_mask_allows_tier($tierMask, (int)($source['tier'] ?? 0));
    }
    if ($tierMask !== null) {
        return key_mask_allows_tier($tierMask, (int)($source['tier'] ?? 0));
    }
    return key_type_allows_tier($keyType, (int)($source['tier'] ?? 0));
}

function source_route_allowed(?int $keyType, array $source, ?int $userId, ?int $tierMask = null): bool
{
    $suid = $source['user_id'] ?? null;
    if ($suid !== null && $suid !== '' && $userId !== null && (int)$suid === $userId) {
        return true; // 用户自有/赞助绑定的源：不看档位，绑上即用
    }
    return source_allowed_for($keyType, $source, $tierMask);
}

function source_supports(array $source, string $model): bool
{
    $models = json_decode((string)($source['models'] ?? ''), true);
    if (!is_array($models) || in_array('*', $models, true)) {
        return true;
    }
    return in_array($model, $models, true);
}
