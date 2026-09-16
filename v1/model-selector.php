<?php
/**
 * 模型选择逻辑：手动指定或 auto 自动选
 */
declare(strict_types=1);

require_once __DIR__ . '/../common/probe.php';

function select_model(array $body, ?int $keyType, ?int $userId, bool $hasMultimodal): array
{
    [$model, $modelTier] = split_model_prefix((string)($body['model'] ?? ''));
    $autoMode = ($model === '' || strtolower($model) === 'auto');
    
    // 除 auto 外必须带档位前缀
    if (!$autoMode && $modelTier === null) {
        reject_bare_model_name($model, $keyType, $userId);
    }
    
    if ($autoMode) {
        return select_auto_model($keyType, $userId, $hasMultimodal);
    } else {
        return select_specific_model($model, $keyType, $userId, $modelTier);
    }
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
    
    client_api_error('模型名必须以档位前缀开头（free/mid/high/paid），请从 /v1/models 获取完整模型 ID；' . $hint, 400, 'model_prefix_required');
}

function select_auto_model(?int $keyType, ?int $userId, bool $hasMultimodal): array
{
    $pick = pick_random_source($keyType, $userId, $hasMultimodal);
    if ($pick === null) {
        if ($hasMultimodal) {
            client_api_error('当前密钥分类下没有支持图片/附件输入的模型可用，请移除附件或改用支持视觉的模型', 400, 'unsupported_content_type');
        }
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
            client_api_error('模型 "' . $model . '" 在 ' . $tierTxt . ' 没有可用的 API 源（不存在、已禁用或已限流）', 503, 'no_source_available');
        }
        if (source_tier_blocked($model, $keyType, $userId)) {
            client_api_error('模型 "' . $model . '" 属于其他分类，你的密钥类型不可调用（免费/中等/高级/付费需严格对应）', 403, 'key_type_mismatch');
        }
        client_api_error('没有可用的 API 源处理模型 "' . $model . '"（可能全部禁用、不支持该模型或已限流）', 503, 'no_source_available');
    }
    return [
        'source' => $source,
        'model' => $model,
        'autoMode' => false,
        'modelTier' => $modelTier,
    ];
}
