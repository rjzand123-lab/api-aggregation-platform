<?php
/**
 * 模型 ID 解析与对外可见清单（Step D：对外裸模型名，旧档位前缀 ID 经别名表继续可用）
 *
 * 职责：① expose_bare_model_ids() 开关（默认 1，0=回滚旧前缀行为）
 *      ② model_resolve_request() 请求名 → [裸名, 强制档位|null]（别名优先，前缀档位语义保留）
 *      ③ model_visible_models() 目录 status=1 ∩ 密钥可达源 → 一模型一行的对外清单
 *
 * 目录/别名表不做跨请求缓存：后台把模型 status 置 0 后必须立刻从列表消失、请求立刻报已下架。
 * 每请求只多两条小查询（47 行目录 + 516 行别名），换取零缓存失效逻辑。
 */
declare(strict_types=1);

require_once __DIR__ . '/model-catalog.php';
require_once __DIR__ . '/model-meta.php';
require_once __DIR__ . '/source-cache.php';
require_once __DIR__ . '/source-perms.php';
require_once __DIR__ . '/anthropic-error.php';

/** 是否对外暴露裸模型 ID（默认开；'0' 回滚到档位前缀旧行为） */
function expose_bare_model_ids(): bool
{
    return setting_get('expose_bare_model_ids', '1') !== '0';
}

/** 目录与别名表（每请求记忆；$reload=true 强制重读，供同请求内改库后的测试使用） */
function model_resolve_maps(bool $reload = false): array
{
    static $memo = null;
    if ($reload) {
        $memo = null;
    }
    return $memo ??= [model_catalog_all(), model_catalog_alias_map()];
}

/**
 * 大小写不敏感索引（目录名 / 别名 → 规范名）。
 * 目录唯一索引本身是大小写不敏感，客户端也可能沿用旧写法（如 Trae 的
 * DeepSeek-V4-Flash 已归一到 deepseek-v4-flash），这里做一次兜底解析。
 * @return array{0:array<string,string>,1:array<string,string>}
 */
function model_resolve_maps_ci(bool $reload = false): array
{
    static $memo = null;
    if ($reload) {
        $memo = null;
    }
    if ($memo === null) {
        [$catalog, $aliases] = model_resolve_maps($reload);
        $lc = [];
        foreach ($catalog as $name => $_) {
            $lc[mb_strtolower((string)$name, 'UTF-8')] = (string)$name;
        }
        $la = [];
        foreach ($aliases as $alias => $name) {
            $la[mb_strtolower((string)$alias, 'UTF-8')] = (string)$name;
        }
        $memo = [$lc, $la];
    }
    return $memo;
}

/** 目录状态：1=存在且可见；0=存在但隐藏；-1=目录里没有这个模型 */
function model_catalog_state(string $name): int
{
    [$catalog] = model_resolve_maps();
    if (!isset($catalog[$name])) {
        return -1;
    }
    return (int)$catalog[$name]['status'] === 1 ? 1 : 0;
}

/** 任一启用源（含 '*' 透传源）是否支持该模型名 */
function model_resolve_source_supports(string $name): bool
{
    if ($name === '') {
        return false;
    }
    foreach (sources_enabled() as $s) {
        if (source_supports($s, $name)) {
            return true;
        }
    }
    return false;
}

/** 别名前缀的档位语义：free/xxx → 0；族前缀（deepseek/xxx、agnes/xxx）→ null（不强制档位） */
function model_alias_tier(string $alias): ?int
{
    $slash = strpos($alias, '/');
    if ($slash === false) {
        return null;
    }
    $words = model_tier_words();
    return $words[strtolower(substr($alias, 0, $slash))] ?? null;
}

/**
 * 请求模型名 → ['model'=>裸名, 'tier'=>强制档位|null]
 * ① 旧 ID 命中别名表 → 用别名指向的裸名；前缀是档位词时仍强制该档位（与旧行为完全一致）
 * ② 命中目录裸名（允许上游名自带 '/'）→ 原样作裸名，档位不再由前缀推导
 * ③ 未登记的档位前缀 → 仍按前缀强制档位（旧客户端 / 仅存在于源的模型不 400）
 * ④ family 族前缀 → 剥掉前缀按裸名（别名表未覆盖时的兜底）
 * ⑤ 其余原样返回，由 model_resolve_guard() 报 model_not_found
 */
function model_resolve_request(string $raw): array
{
    $raw = trim($raw);
    if ($raw === '') {
        return ['model' => '', 'tier' => null];
    }
    [$catalog, $aliases] = model_resolve_maps();
    [$catalogCi, $aliasesCi] = model_resolve_maps_ci();
    $lower = mb_strtolower($raw, 'UTF-8');
    if (isset($aliases[$raw])) {
        return ['model' => (string)$aliases[$raw], 'tier' => model_alias_tier($raw)];
    }
    if (isset($aliasesCi[$lower])) {
        return ['model' => $aliasesCi[$lower], 'tier' => model_alias_tier($raw)];
    }
    if (isset($catalog[$raw])) {
        return ['model' => $raw, 'tier' => null];
    }
    // 大小写变体（历史写法/其他渠道写法）→ 归一到目录规范名
    if (isset($catalogCi[$lower])) {
        return ['model' => $catalogCi[$lower], 'tier' => null];
    }
    if (model_resolve_source_supports($raw)) {
        return ['model' => $raw, 'tier' => null];
    }
    [$stripped, $tier] = split_model_prefix($raw);
    if ($tier !== null) {
        // 前缀剥离后再解析一次别名/大小写，旧前缀 ID 不会因为模型改名而 404
        $sLower = mb_strtolower($stripped, 'UTF-8');
        $name = $aliases[$stripped] ?? $aliasesCi[$sLower] ?? $catalog[$stripped] ?? $catalogCi[$sLower] ?? $stripped;
        return ['model' => (string)$name, 'tier' => $tier];
    }
    if ($stripped !== $raw) {
        $sLower = mb_strtolower($stripped, 'UTF-8');
        $name = $aliases[$stripped] ?? $aliasesCi[$sLower] ?? $catalog[$stripped] ?? $catalogCi[$sLower] ?? $stripped;
        return ['model' => (string)$name, 'tier' => null];
    }
    return ['model' => $raw, 'tier' => null];
}

/** 裸名可用性守卫：目录隐藏 → 已下架；目录/启用源都没有 → model_not_found */
function model_resolve_guard(string $model): void
{
    $state = model_catalog_state($model);
    if ($state === 1) {
        return;
    }
    if ($state === 0) {
        client_api_error('模型 "' . $model . '" 已下架或暂不可用，请从 /v1/models 获取当前可用模型', 503, 'no_source_available');
    }
    if (!model_resolve_source_supports($model)) {
        client_api_error('模型 "' . $model . '" 不存在，请从 /v1/models 获取可用模型名', 400, 'model_not_found');
    }
}

/**
 * 合并同模型多源标签（与列表排序口径一致）：
 * 免费取任一、速度取最小正值、参考分取最高（coding_ref 与其备注/时间同源）。
 */
function model_labels_merge(array $metas): array
{
    $labels = ['speed_ms' => 0, 'is_free' => false, 'vision' => false, 'coding' => false, 'chat' => false,
        'coding_ref' => null, 'coding_ref_note' => null, 'coding_ref_at' => null];
    $bestRef = 0;
    $hasMeta = false;
    foreach ($metas as $m) {
        if (!is_array($m)) {
            continue;
        }
        $hasMeta = true;
        $labels['is_free'] = $labels['is_free'] || (int)$m['is_free'] === 1;
        $labels['vision']  = $labels['vision']  || (int)$m['vision'] === 1;
        $labels['coding']  = $labels['coding']  || (int)$m['coding'] === 1;
        $labels['chat']    = $labels['chat']    || (int)$m['chat'] === 1;
        $sp = (int)$m['speed_ms'];
        if ($sp > 0 && ($labels['speed_ms'] === 0 || $sp < $labels['speed_ms'])) {
            $labels['speed_ms'] = $sp;
        }
        if ((int)$m['coding_ref'] > $bestRef) {
            $bestRef = (int)$m['coding_ref'];
            $labels['coding_ref'] = $bestRef;
            $labels['coding_ref_note'] = $m['coding_ref_note'] ?: null;
            $labels['coding_ref_at'] = $m['coding_ref_at'] ?: null;
        }
    }
    if (!$hasMeta) {
        $labels['chat'] = true; // 完全没有标签的模型按「可聊天」处理（与旧列表默认一致）
    }
    return $labels;
}

/**
 * 对外可见模型清单：model_catalog.status=1 ∩ 该密钥可达源支持，一模型一行（按裸名去重）。
 * $withCaps=true 时叠加各可达源探测到的上游能力（v1 /models 用；用户端列表不探测、只用目录能力）。
 * 行内附 _source/_tier（该模型首个可达源）供用户端模型列表展示，/v1 输出前会剥掉。
 */
function model_visible_models(?int $keyType, ?int $userId, bool $reload = false, bool $withCaps = false): array
{
    [$catalog] = model_resolve_maps($reload);
    $metaAll = model_meta_all();
    $canProbe = $withCaps && function_exists('source_model_capabilities') && function_exists('curl_apply_proxy');
    $agg = [];
    foreach (sources_for_user($userId) as $s) {
        if (!source_route_allowed($keyType, $s, $userId)) {
            continue;
        }
        $models = json_decode((string)($s['models'] ?? ''), true);
        if (!is_array($models)) {
            continue;
        }
        $caps = $canProbe ? source_model_capabilities($s) : [];
        foreach ($models as $m) {
            $m = (string)$m;
            if ($m === '*' || !isset($catalog[$m]) || (int)$catalog[$m]['status'] !== 1) {
                continue;
            }
            $baseCaps = is_array($catalog[$m]['capabilities_arr'] ?? null) ? $catalog[$m]['capabilities_arr'] : [];
            $agg[$m] ??= ['caps' => $baseCaps, 'meta' => [], '_source' => (string)$s['name'], '_tier' => (int)$s['tier']];
            if (isset($caps[$m]) && is_array($caps[$m])) {
                foreach ($caps[$m] as $ck => $cv) {
                    if ($cv) {
                        $agg[$m]['caps'][$ck] = true;
                    }
                }
            }
            $agg[$m]['meta'][] = $metaAll[(int)$s['id']][$m] ?? null;
        }
    }
    $out = [];
    $now = time();
    foreach ($agg as $name => $a) {
        $out[$name] = [
            'id' => (string)$name, 'object' => 'model', 'created' => $now, 'owned_by' => 'api-gateway',
            'capabilities' => $a['caps'], 'labels' => model_labels_merge($a['meta']),
            '_source' => $a['_source'], '_tier' => $a['_tier'],
        ];
    }
    return $out;
}
