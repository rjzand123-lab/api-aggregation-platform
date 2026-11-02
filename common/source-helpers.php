<?php
/**
 * 源辅助函数（其他模型列表、计数更新）
 */
declare(strict_types=1);

function source_other_models(array $source, string $currentModel): array
{
    $models = json_decode((string)($source['models'] ?? ''), true);
    if (!is_array($models) || in_array('*', $models, true)) {
        return [];
    }
    
    $others = [];
    foreach ($models as $m) {
        $mStr = (string)$m;
        if ($mStr !== '*' && $mStr !== $currentModel) {
            $others[] = $mStr;
        }
    }
    return $others;
}

function source_count(int $sourceId, string $field, bool $success): void
{
    if ($success) {
        db()->prepare('UPDATE api_sources SET success_count = success_count + 1, request_count = request_count + 1, last_used = NOW() WHERE id = ?')->execute([$sourceId]);
    } else {
        db()->prepare('UPDATE api_sources SET fail_count = fail_count + 1, request_count = request_count + 1, last_used = NOW() WHERE id = ?')->execute([$sourceId]);
    }
}
