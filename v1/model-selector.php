<?php
/**
 * 模型选择逻辑：手动指定或 auto 自动选
 */
declare(strict_types=1);

require_once __DIR__ . '/../common/probe.php';
require_once __DIR__ . '/../common/model-resolve.php';
require_once __DIR__ . '/../common/source-cooldown-wait.php';
require_once __DIR__ . '/../common/wait-no-source.php';

function select_model(array $body, ?int $keyType, ?int $userId, bool $hasMultimodal): array
{
    $raw = (string)($body['model'] ?? '');
    // 新模式（默认）：裸模型名，档位不再由前缀推导；旧前缀 ID 走别名表，行为不变
    if (expose_bare_model_ids()) {
        return select_bare_model($raw, $keyType, $userId, $hasMultimodal);
    }
    // 以下为 expose_bare_model_ids=0 的回滚分支：维持「必须带档位前缀」的旧行为
    [$model, $modelTier] = split_model_prefix($raw);
    $autoMode = ($model === '' || strtolower($model) === 'auto');
    
    // 除 auto 外必须能解析档位：档位模式裸名拒绝；family 模式裸名/族前缀走源推导
    if (!$autoMode && $modelTier === null) {
        if (naming_mode() === 'family') {
            return select_family_model($model, $keyType, $userId);
        }
        reject_bare_model_name($model, $keyType, $userId);
    }
    
    if ($autoMode) {
        return select_auto_model($keyType, $userId, $hasMultimodal);
    } else {
        return select_specific_model($model, $keyType, $userId, $modelTier);
    }
}

/**
 * 裸名模式选源（expose_bare_model_ids=1）：
 * - 别名命中（free/xxx、免费/xxx、agnes/xxx…）→ 裸名 + 前缀档位（带档位前缀仍强制该档位）
 * - 裸名命中目录/源 → 不推导档位，同模型多档位交给 pick_source 的免费优先/速度/优先级规则
 * - 目录隐藏 → 已下架；完全不认识 → model_not_found；认识但当前密钥不可达 → 无可用源/类型不符
 */
function select_bare_model(string $raw, ?int $keyType, ?int $userId, bool $hasMultimodal): array
{
    $raw = trim($raw);
    if ($raw === '' || strtolower($raw) === 'auto') {
        return select_auto_model($keyType, $userId, $hasMultimodal);
    }
    $resolved = model_resolve_request($raw);
    $model = (string)$resolved['model'];
    model_resolve_guard($model);
    return select_specific_model($model, $keyType, $userId, $resolved['tier']);
}

function reject_bare_model_name(string $model, ?int $keyType, ?int $userId): void
{
    $reachable = [];
    foreach (sources_for_user($userId) as $s) {
        if (!source_route_allowed($keyType, $s, $userId)) {
            continue;
        }
        if (!source_supports($s, $model)) {
            continue;
        }
        $reachable[tier_model_prefix((int)$s['tier'])] = true;
    }
    
    if ($reachable) {
        $hint = '该模型可用档位：';
        foreach (array_keys(model_tier_prefixes()) as $p) {
            if (isset($reachable[$p])) {
                $hint .= $p . '/' . $model . '  ';
            }
        }
    } else {
        $hint = '当前密钥下没有任何启用源支持该模型';
    }
    
    $prefixTxt = implode('/', array_keys(model_tier_prefixes()));
    if (naming_mode() === 'family') {
        client_api_error('模型 "' . $model . '" 无法匹配到任何可用的 API 源模型，请从 /v1/models 获取完整模型 ID；' . $hint, 400, 'model_not_found');
    }
    client_api_error('模型名必须以档位前缀开头（' . $prefixTxt . '），请从 /v1/models 获取完整模型 ID；' . $hint, 400, 'model_prefix_required');
}

/**
 * family 命名模式：模型名可带族前缀（deepseek/xxx）或裸名，档位由「密钥可达源」推导。
 * 同名模型跨档位存在时返回歧义错误（提示改用档位前缀调用或切换命名模式）。
 */
function select_family_model(string $model, ?int $keyType, ?int $userId): array
{
    $reachable = []; // tier => true（存在密钥可达且支持该模型的源）
    $matched = null; // 命中的裸模型名（优先原样，其次剥族前缀）
    $cands = [$model];
    $slash = strpos($model, '/');
    if ($slash !== false) {
        $cands[] = substr($model, $slash + 1);
    }
    foreach ($cands as $cand) {
        foreach (sources_for_user($userId) as $s) {
            if (!source_route_allowed($keyType, $s, $userId)) {
                continue;
            }
            if (!source_supports($s, $cand)) {
                continue;
            }
            $reachable[(int)$s['tier']] = true;
            $matched = $cand;
        }
    }
    if ($matched === null) {
        reject_bare_model_name($model, $keyType, $userId);
    }
    if (count($reachable) > 1) {
        $firstTier = (int)array_key_first($reachable);
        client_api_error(
            '模型 "' . $model . '" 在多个档位（' . implode('/', array_keys(model_tier_prefixes())) . '）都有可用源，无法确定档位；'
            . '请改用带档位前缀调用（如 ' . tier_model_prefix($firstTier) . '/' . $matched . '），或在后台切换命名模式',
            400,
            'model_tier_ambiguous'
        );
    }
    return select_specific_model($matched, $keyType, $userId, (int)array_key_first($reachable));
}

function select_auto_model(?int $keyType, ?int $userId, bool $hasMultimodal): array
{
    $pick = pick_random_source($keyType, $userId, $hasMultimodal);
    if ($pick === null) {
        if ($hasMultimodal) {
            client_api_error('当前密钥分类下没有支持图片/附件输入的模型可用，请移除附件或改用支持视觉的模型', 400, 'unsupported_content_type');
        }
        // 冷却中：给出 429 + Retry-After，让客户端按限流退避重试，而不是笼统的 503
        cooldown_reject_if_waiting(cooldown_wait_any($keyType, $userId));
        wait_no_source_throw(10); // 流式：等待恢复而不是结束对话
        client_api_error('没有可用的 API 源（可能全部禁用或已限流）', 503, 'no_source_available');
    }
    return [
        'source' => $pick['source'],
        'model' => $pick['model'],
        'autoMode' => true,
        'modelTier' => null,
    ];
}

function select_specific_model(string $model, ?int $keyType, ?int $userId, ?int $modelTier): array
{
    $source = pick_source($model, $keyType, $userId, $modelTier);
    if ($source === null) {
        $tierTxt = $modelTier !== null ? tier_model_prefix($modelTier) . ' 档' : '对应档位';
        if ($modelTier !== null) {
            cooldown_reject_if_waiting(cooldown_wait_model($model, $keyType, $userId, $modelTier));
            wait_no_source_throw(10);
            client_api_error('模型 "' . $model . '" 在 ' . $tierTxt . ' 没有可用的 API 源（不存在、已禁用或已限流）', 503, 'no_source_available');
        }
        if (source_tier_blocked($model, $keyType, $userId)) {
            client_api_error('模型 "' . $model . '" 属于其他分类，你的密钥类型不可调用（免费/中等/高级/付费需严格对应）', 403, 'key_type_mismatch');
        }
        cooldown_reject_if_waiting(cooldown_wait_model($model, $keyType, $userId));
        wait_no_source_throw(10);
        client_api_error('没有可用的 API 源处理模型 "' . $model . '"（可能全部禁用、不支持该模型或已限流）', 503, 'no_source_available');
    }
    return [
        'source' => $source,
        'model' => $model,
        'autoMode' => false,
        'modelTier' => $modelTier,
    ];
}
