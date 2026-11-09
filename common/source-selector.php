<?php
/**
 * 源选择逻辑（按优先级、密钥类型、档位过滤）
 */
declare(strict_types=1);
require_once __DIR__ . '/source-cache.php';
require_once __DIR__ . '/source-perms.php';
require_once __DIR__ . '/source-ratelimit.php';
require_once __DIR__ . '/source-models.php';
require_once __DIR__ . '/model-meta.php';
require_once __DIR__ . '/settings.php';
require_once __DIR__ . '/abilities.php';
require_once __DIR__ . '/source-cooldown.php';
/**
 * 统一的候选源列表：过滤（档位/权限/支持模型/未限流/未冷却）后按 免费→速度→priority→id 排序。
 * pick_source / pick_source_after / 多备源遍历共用，保证主源与备源口径一致（同分用 id 兜底）。
 * @param array<int> $excludeIds 需排除的源 id（已尝试过的主源/备源）
 */
function source_candidates(string $model, array $excludeIds = [], ?int $keyType = null, ?int $userId = null, ?int $tierHint = null, ?int $tierMask = null): array
{
    $skip = [];
    foreach ($excludeIds as $eid) {
        $skip[(int)$eid] = true;
    }
    // 开关关闭：$abilIds=null，循环与原线性扫描一致；开启：先按索引缩小候选，后续过滤不变
    $abilIds = route_use_abilities() ? selector_ability_ids($model) : null;
    // 索引未命中→回退扫描（索引未重建或 '*' 透传源场景），避免"索引一空就 503"
    if ($abilIds !== null && !$abilIds) {
        $abilIds = null;
    }
    $candidates = [];
    foreach (sources_for_user($userId) as $source) {
        $sid = (int)$source['id'];
        if (isset($skip[$sid])) {
            continue;
        }
        // 用户自有源由用户端路由直接改写、无重建钩子（不在本次可改范围），保持原扫描行为
        if ($abilIds !== null && ($source['user_id'] ?? null) === null && !isset($abilIds[$sid])) {
            continue;
        }
        if ($tierHint !== null && (int)$source['tier'] !== $tierHint) {
            continue;
        }
        if (!source_route_allowed($keyType, $source, $userId, $tierMask)) {
            continue;
        }
        if (!source_supports($source, $model)) {
            continue;
        }
        if (source_rate_limited($sid, $model)) {
            continue;
        }
        // 源级冷却：限流/凭据失效/上游故障后的恢复时刻未到，不参与选择（放在限流检查旁边）
        if (source_cooldown_active($sid)) {
            continue;
        }
        $candidates[] = $source;
    }
    if ($candidates) {
        return source_candidates_sort($candidates, $model);
    }
    return [];
}

/** 候选源排序：免费→速度→priority→id（同分用 id 兜底，避免 usort 不稳定导致选源抖动） */
function source_candidates_sort(array $candidates, string $model): array
{
    // 取各候选源中该模型的标签（speed_ms / is_free）用于排序
    $meta = model_meta_all();
    usort($candidates, static function (array $a, array $b) use ($meta, $model) {
        $ma = $meta[(int)$a['id']][$model] ?? null;
        $mb = $meta[(int)$b['id']][$model] ?? null;
        $af = $ma ? (int)$ma['is_free'] : 0;
        $bf = $mb ? (int)$mb['is_free'] : 0;
        if ($af !== $bf) return $bf - $af;               // 免费优先
        $as = $ma ? (int)$ma['speed_ms'] : 0;
        $bs = $mb ? (int)$mb['speed_ms'] : 0;
        if ($as !== $bs) return ($as === 0 ? 1 : $as) - ($bs === 0 ? 1 : $bs); // 速度快优先，未测=最慢
        $pd = (int)$a['priority'] - (int)$b['priority'];
        return $pd !== 0 ? $pd : (int)$a['id'] - (int)$b['id']; // 原优先级兜底 + 确定性 tiebreak
    });
    return $candidates;
}
/** 主源：排序后的第一个候选 */
function pick_source(string $model, ?int $keyType = null, ?int $userId = null, ?int $tierHint = null, ?int $tierMask = null): ?array
{
    $candidates = source_candidates($model, [], $keyType, $userId, $tierHint, $tierMask);
    return $candidates[0] ?? null;
}
/** 备源：排除 $excludeId 后排序最靠前的候选（排序与 pick_source 一致） */
function pick_source_after(string $model, int $excludeId, ?int $keyType = null, ?int $userId = null, ?int $tierHint = null, ?int $tierMask = null): ?array
{
    $candidates = source_candidates($model, [$excludeId], $keyType, $userId, $tierHint, $tierMask);
    return $candidates[0] ?? null;
}
/**
 * 多备源遍历用：返回排除已尝试源后的完整候选列表（顺序同 pick_source），
 * 调用方取 [0] 逐个试，天然支持「排除多个已尝试源」。
 * @param array<int> $excludeIds
 */
function pick_source_all(string $model, array $excludeIds = [], ?int $keyType = null, ?int $userId = null, ?int $tierHint = null, ?int $tierMask = null): array
{
    return source_candidates($model, $excludeIds, $keyType, $userId, $tierHint, $tierMask);
}
function source_tier_blocked(string $model, ?int $keyType, ?int $userId = null, ?int $tierMask = null): bool
{
    foreach (sources_for_user($userId) as $source) {
        if (!source_supports($source, $model)) {
            continue;
        }
        if (!source_route_allowed($keyType, $source, $userId, $tierMask)) {
            return true;
        }
    }
    return false;
}
function pick_random_source(?int $keyType, ?int $userId = null, bool $requireVision = false, ?int $tierMask = null): ?array
{
    $candidates = [];
    foreach (sources_for_user($userId) as $source) {
        if (!source_route_allowed($keyType, $source, $userId, $tierMask)) {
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
    // auto 模式同样免费+快优先（取 speed_ms 最低的候选源；未测速=最慢兜底），随机退化为排序后取最优
    $metaAll = model_meta_all();
    usort($candidates, static function (array $a, array $b) use ($metaAll) {
        $modelsA = json_decode((string)($a['models'] ?? ''), true);
        $modelsB = json_decode((string)($b['models'] ?? ''), true);
        $getSpeed = static function (array $src, mixed $models) use ($metaAll): int {
            if (!is_array($models)) return 0;
            $best = 0;
            $isFree = 0;
            foreach ($models as $m) {
                if ((string)$m === '*') continue;
                $meta = $metaAll[(int)$src['id']][(string)$m] ?? null;
                if ($meta) {
                    $isFree = max($isFree, (int)$meta['is_free']);
                    if ((int)$meta['speed_ms'] > 0) {
                        $best = $best === 0 ? (int)$meta['speed_ms'] : min($best, (int)$meta['speed_ms']);
                    }
                }
            }
            return $isFree * 1000000 + ($best === 0 ? 1000000 : $best); // 免费优先于速度
        };
        $sa = $getSpeed($a, $modelsA);
        $sb = $getSpeed($b, $modelsB);
        if ($sa !== $sb) return $sa - $sb;
        return (int)$a['priority'] - (int)$b['priority']; // 原优先级兜底
    });
    $source = $candidates[0];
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
        // auto 不应选到后台已隐藏（model_catalog.status=0）的模型；
        // 全部都被隐藏时保留原候选，避免 auto 直接失效。
        if ($real && function_exists('db_has_table') && db_has_table('model_catalog')) {
            require_once __DIR__ . '/model-catalog.php';
            $hidden = [];
            foreach (model_catalog_all() as $name => $row) {
                if ((int)($row['status'] ?? 1) !== 1) {
                    $hidden[(string)$name] = true;
                }
            }
            if ($hidden) {
                $visible = array_values(array_filter($real, static fn($m): bool => !isset($hidden[(string)$m])));
                if ($visible) {
                    $real = $visible;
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
