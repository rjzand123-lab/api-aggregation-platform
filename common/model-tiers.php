<?php
/**
 * 模型档位前缀体系（free/mid/high/paid）
 */
declare(strict_types=1);

function model_tier_prefixes(): array
{
    return ['free' => 0, 'mid' => 1, 'high' => 2, 'paid' => 3];
}

function tier_model_prefix(int $tier): string
{
    $map = ['free', 'mid', 'high', 'paid'];
    return $map[$tier] ?? 'free';
}

function split_model_prefix(string $model): array
{
    $slash = strpos($model, '/');
    if ($slash === false) {
        return [$model, null];
    }
    
    $p = strtolower(substr($model, 0, $slash));
    $tiers = model_tier_prefixes();
    if (isset($tiers[$p])) {
        return [substr($model, $slash + 1), $tiers[$p]];
    }
    
    return [$model, null];
}
