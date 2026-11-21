<?php
/**
 * 模型标签与全局模型目录的同步层：目录标签覆盖表 / 套用 / 保存时写回 model_catalog
 * 由 common/model-meta.php 加载；目录表读写函数在 common/model-catalog.php。
 */
declare(strict_types=1);

/**
 * 目录标签覆盖表：[model_name => [is_free,vision,coding,coding_ref,coding_manual]]。
 * vision/coding 在 capabilities JSON 里，键缺失=目录未记录该能力 → 回退 model_meta 原值；目录未建时返回空。
 */
function model_meta_catalog_labels(): array
{
    if (!function_exists('model_catalog_all') || !function_exists('db_has_table') || !db_has_table('model_catalog')) {
        return [];
    }
    $out = [];
    foreach (model_catalog_all() as $name => $row) {
        $cap = is_array($row['capabilities_arr'] ?? null) ? $row['capabilities_arr'] : [];
        $labels = [
            'is_free' => (int)($row['is_free'] ?? 0) === 1 ? 1 : 0,
            'coding_ref' => max(0, min(100, (int)($row['coding_ref'] ?? 0))),
            'coding_manual' => (int)($row['coding_manual'] ?? 0) === 1 ? 1 : 0,
        ];
        foreach (['vision', 'coding'] as $capKey) { // 只覆盖目录明确记录的能力键
            if (array_key_exists($capKey, $cap)) { $labels[$capKey] = !empty($cap[$capKey]) ? 1 : 0; }
        }
        $out[(string)$name] = $labels;
    }
    return $out;
}

/** 单条 meta 套用目录标签：目录有该模型才覆盖，缺模型保持原值（旧行为） */
function model_meta_with_catalog(array $meta, string $modelId, array $labels): array
{
    return isset($labels[$modelId]) ? array_merge($meta, $labels[$modelId]) : $meta;
}

/**
 * 保存标签时同步全局目录（按 model_name）：已有行参数化 UPDATE（upsert 白名单不含 vision/coding 等列，
 * 已有行会被忽略）；目录缺行则 upsert 新建。
 */
function model_meta_catalog_write(string $modelName, array $labels): void
{
    if (!db_has_table('model_catalog')) {
        return;
    }
    $vision = (int)($labels['vision'] ?? 0) === 1;
    $coding = (int)($labels['coding'] ?? 0) === 1;
    $stmt = db()->prepare('SELECT id, capabilities FROM model_catalog WHERE model_name = ?');
    $stmt->execute([$modelName]);
    $old = $stmt->fetch();
    if ($old === false) {
        model_catalog_upsert([
            'model_name' => $modelName, 'is_free' => (int)($labels['is_free'] ?? 0) === 1 ? 1 : 0,
            'coding_ref' => max(0, min(100, (int)($labels['coding_ref'] ?? 0))),
            'coding_manual' => (int)($labels['coding_manual'] ?? 0) === 1 ? 1 : 0,
            'capabilities' => ['vision' => $vision, 'coding' => $coding],
        ]);
        return;
    }
    $cap = json_decode((string)($old['capabilities'] ?? ''), true);
    $cap = is_array($cap) ? $cap : [];
    $cap['vision'] = $vision; // 只覆盖 vision/coding，保留其他能力键
    $cap['coding'] = $coding;
    db()->prepare('UPDATE model_catalog SET is_free = ?, coding_ref = ?, coding_manual = ?, capabilities = ? WHERE model_name = ?')
        ->execute([
            (int)($labels['is_free'] ?? 0) === 1 ? 1 : 0, max(0, min(100, (int)($labels['coding_ref'] ?? 0))),
            (int)($labels['coding_manual'] ?? 0) === 1 ? 1 : 0,
            json_encode($cap, JSON_UNESCAPED_UNICODE), $modelName,
        ]);
}
