<?php
/**
 * 模型级标签读写（model_meta 表 + 全局目录 model_catalog）
 *
 * 语义收敛：speed_ms/speed_at 仍按 (source_id, model_id) 存 model_meta（同模型跨源速度不同）；
 * is_free/vision/coding/coding_ref/coding_manual 以 model_catalog（按 model_name）为准，
 * model_meta 同名列只作「目录缺该模型」的回退值（读取时由 model_meta_catalog_labels() 覆盖，
 * 故 /v1/models、common/source-selector.php 调用方签名与返回结构不变）。
 * coding_ref(0-100)：脚本自动打分，≥阈值自动勾「编程」；人工填过（coding_manual=1）人工值优先。
 */
declare(strict_types=1);

require_once __DIR__ . '/model-catalog.php';

/** 编程勾选阈值（settings 表，默认 65）：coding_ref ≥ 阈值 → 视为编程模型 */
function coding_ref_threshold(): int
{
    $stmt = db()->prepare('SELECT svalue FROM settings WHERE skey = ?');
    $stmt->execute(['coding_ref_threshold']);
    $v = (int)$stmt->fetchColumn();
    return ($v >= 10 && $v <= 100) ? $v : 65;
}
/** model_meta 原始行 → 统一返回结构（字段名/顺序与历史一致，调用方无需改动） */
function model_meta_row(array $row): array
{
    return [
        'speed_ms' => (int)$row['speed_ms'], 'is_free' => (int)$row['is_free'],
        'vision' => (int)$row['vision'], 'coding' => (int)$row['coding'],
        'chat' => (int)$row['chat'], 'speed_at' => $row['speed_at'] ?? null,
        'coding_ref' => (int)$row['coding_ref'], 'coding_ref_note' => (string)$row['coding_ref_note'],
        'coding_ref_at' => $row['coding_ref_at'] ?? null, 'coding_manual' => (int)$row['coding_manual'],
        'multiplier' => isset($row['multiplier']) ? (float)$row['multiplier'] : null,
    ];
}

/** 倍率归一：null/''/非数字 → NULL；否则 max(0, round(v,4))（0 是合法倍率，不能当空值） */
function model_meta_multiplier(mixed $v): ?float
{
    return (is_int($v) || is_float($v) || (is_string($v) && is_numeric(trim($v))))
        ? round(max(0.0, (float)$v), 4) : null;
}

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

/** 读取某源「未套目录覆盖」的原始 model_meta 行：保存时用它保留既有脚本分/备注 */
function model_meta_raw_for_source(int $sourceId): array
{
    if ($sourceId <= 0) { return []; }
    $stmt = db()->prepare('SELECT model_id, speed_ms, is_free, vision, coding, chat, speed_at, coding_ref, coding_ref_note, coding_ref_at, coding_manual, multiplier FROM model_meta WHERE source_id = ?');
    $stmt->execute([$sourceId]);
    $out = [];
    foreach ($stmt->fetchAll(PDO::FETCH_ASSOC) as $row) { $out[$row['model_id']] = model_meta_row($row); }
    return $out;
}

/** 取某源全部模型标签：model_id => meta（速度按源；全局标签以目录为准，目录缺模型回退 model_meta） */
function model_meta_for_source(int $sourceId): array
{
    $labels = model_meta_catalog_labels();
    $out = [];
    foreach (model_meta_raw_for_source($sourceId) as $modelId => $meta) {
        $out[$modelId] = model_meta_with_catalog($meta, (string)$modelId, $labels);
    }
    return $out;
}

/** 计算编程参考分四元组 [ref, note, at, coding_manual]：显式填写=人工录入，否则保留既有值 */
function model_meta_ref_fields(array $m, ?array $prev): array
{
    $raw = trim((string)($m['coding_ref'] ?? ''));
    if ($raw !== '') {
        $note = !empty($m['coding_ref_note']) ? trim((string)$m['coding_ref_note']) : ('人工录入 ' . date('Y-m-d'));
        return [max(0, min(100, (int)$raw)), $note, date('Y-m-d H:i:s'), 1];
    }
    $note = !empty($m['coding_ref_note']) ? trim((string)$m['coding_ref_note']) : (string)($prev['coding_ref_note'] ?? '');
    $at = !empty($m['coding_ref_at']) ? (string)$m['coding_ref_at'] : ($prev['coding_ref_at'] ?? null);
    return [(int)($prev['coding_ref'] ?? 0), $note, $at, (int)($prev['coding_manual'] ?? 0) === 1 ? 1 : 0];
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

/**
 * 批量保存/覆盖某源的模型标签（全量替换：只处理传入的 model_id）。速度写 model_meta，
 * 全局标签同时写 model_catalog（按 model_name）→ 后台改标签即刻影响全局模型。
 * coding_ref：前端显式填写 → 人工录入（coding_manual=1）；留空/未传 → 保留库中既有值。
 */
function model_meta_save(int $sourceId, array $metaMap): void
{
    if ($sourceId <= 0 || !$metaMap) {
        return;
    }
    $existing = model_meta_raw_for_source($sourceId); // 原始值：保存时不被目录标签反向覆盖
    db()->prepare('DELETE FROM model_meta WHERE source_id = ?')->execute([$sourceId]); // 全量覆盖语义
    $stmt = db()->prepare(
        'INSERT INTO model_meta (source_id, model_id, speed_ms, is_free, vision, coding, chat, speed_at, coding_ref, coding_ref_note, coding_ref_at, coding_manual, multiplier)
         VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)'
    );
    foreach ($metaMap as $modelId => $m) {
        $modelId = trim((string)$modelId);
        if ($modelId === '') {
            continue;
        }
        $prev = $existing[$modelId] ?? null;
        [$ref, $note, $at, $manual] = model_meta_ref_fields($m, $prev);
        $row = [
            'speed_ms' => max(0, (int)($m['speed_ms'] ?? 0)),
            'is_free' => (int)($m['is_free'] ?? 0) ? 1 : 0,
            'vision' => (int)($m['vision'] ?? 0) ? 1 : 0,
            'coding' => (int)($m['coding'] ?? 0) ? 1 : 0,
            'chat' => (int)($m['chat'] ?? 1) ? 1 : 0,
            'speed_at' => !empty($m['speed_at']) ? (string)$m['speed_at'] : ($prev['speed_at'] ?? null),
            'coding_ref' => $ref, 'coding_ref_note' => $note,
            'coding_ref_at' => ($at !== null && $at !== '') ? (string)$at : null,
            'coding_manual' => $manual,
            'multiplier' => model_meta_multiplier($m['multiplier'] ?? null),
        ];
        $stmt->execute([$sourceId, $modelId, $row['speed_ms'], $row['is_free'], $row['vision'],
            $row['coding'], $row['chat'], $row['speed_at'], $row['coding_ref'],
            $row['coding_ref_note'], $row['coding_ref_at'], $row['coding_manual'], $row['multiplier']]);
        model_meta_catalog_write($modelId, $row); // 源弹窗里改标签 → 立即写全局目录
    }
}

/** 更新单个模型的测速结果（保留人工标签不动） */
function model_meta_update_speed(int $sourceId, string $modelId, int $speedMs): void
{
    if ($sourceId <= 0 || $modelId === '') {
        return;
    }
    db()->prepare(
        'UPDATE model_meta SET speed_ms = ?, speed_at = NOW() WHERE source_id = ? AND model_id = ?'
    )->execute([max(0, $speedMs), $sourceId, $modelId]);
}

/** 全部源标签：source_id => (model_id => meta)，供 /v1/models 批量附加；速度按源，全局标签取目录。 */
function model_meta_all(): array
{
    $labels = model_meta_catalog_labels();
    $rows = db()->query('SELECT source_id, model_id, speed_ms, is_free, vision, coding, chat, speed_at, coding_ref, coding_ref_note, coding_ref_at, coding_manual, multiplier FROM model_meta')->fetchAll(PDO::FETCH_ASSOC);
    $out = [];
    foreach ($rows as $row) {
        $out[(int)$row['source_id']][$row['model_id']] =
            model_meta_with_catalog(model_meta_row($row), (string)$row['model_id'], $labels);
    }
    return $out;
}
