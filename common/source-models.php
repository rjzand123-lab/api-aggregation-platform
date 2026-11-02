<?php
/**
 * 源模型映射与视觉能力检查
 */
declare(strict_types=1);

function source_map_model(array $source, string $model): string
{
    $map = json_decode((string)($source['model_map'] ?? ''), true);
    if (is_array($map) && isset($map[$model])) {
        return (string)$map[$model];
    }
    return $model;
}

function source_vision_models(array $source): array
{
    $v = json_decode((string)($source['vision_models'] ?? '[]'), true);
    if (!is_array($v)) {
        return [];
    }
    return array_values(array_filter($v, static fn($m) => (string)$m !== '*'));
}

function source_has_vision(array $source): bool
{
    return (bool)source_vision_models($source);
}

function source_model_vision_capable(array $source, string $model): bool
{
    $v = json_decode((string)($source['vision_models'] ?? '[]'), true);
    return is_array($v) && (in_array('*', $v, true) || in_array($model, $v, true));
}
