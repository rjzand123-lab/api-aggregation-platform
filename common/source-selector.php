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

/**
 * 按 免费→快→优先级 排序的源选择（同模型多源时优先免费+快）
 * 用模型标签 model_meta 排序：is_free=1 优先；同免费档次内 speed_ms 小的优先；
 * 未打标签/未测速的源按 priority 兜底，保持原「优先级越小越先用」语义。
 */
function pick_source(string $model, ?int $keyType = null, ?int $userId = null, ?int $tierHint = null): ?array
{
    $candidates = [];
    // 开关关闭：$abilIds=null，循环与原线性扫描逐字一致；开启：先按索引缩小候选，后续过滤不变
    $abilIds = route_use_abilities() ? selector_ability_ids($model) : null;
    // 索引未命中→回退扫描（索引未重建或 '*' 透传源场景），避免"索引一空就 503"
    if ($abilIds !== null && !$abilIds) {
        $abilIds = null;
    }
    foreach (sources_for_user($userId) as $source) {
        // 用户自有源由用户端路由直接改写、无重建钩子（不在本次可改范围），保持原扫描行为
        if ($abilIds !== null && ($source['user_id'] ?? null) === null && !isset($abilIds[(int)$source['id']])) {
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
        $candidates[] = $source;
    }
    if (!$candidates) {
        return null;
    }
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
        return (int)$a['priority'] - (int)$b['priority']; // 原优先级兜底
    });
    return $candidates[0];
}

function pick_source_after(string $model, int $excludeId, ?int $keyType = null, ?int $userId = null, ?int $tierHint = null): ?array
{
    // 同 pick_source：开关关闭时 $abilIds=null，行为与原线性扫描完全一致
    $abilIds = route_use_abilities() ? selector_ability_ids($model) : null;
    // 索引未命中→回退扫描（索引未重建或 '*' 透传源场景），避免"索引一空就 503"
    if ($abilIds !== null && !$abilIds) {
        $abilIds = null;
    }
    foreach (sources_for_user($userId) as $source) {
        if ((int)$source['id'] === $excludeId) {
            continue;
        }
        if ($abilIds !== null && ($source['user_id'] ?? null) === null && !isset($abilIds[(int)$source['id']])) {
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
