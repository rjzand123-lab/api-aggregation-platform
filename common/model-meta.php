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
require_once __DIR__ . '/model-meta-catalog.php';
require_once __DIR__ . '/model-meta-effort.php';
require_once __DIR__ . '/thinking-mode.php';
// 能力列的三态/整数归一（本文件读 model_meta 时用；也供 context-budget/param-profile 消费）
require_once __DIR__ . '/model-capability.php';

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
        // 思考档位声明（JSON 原文）：为空表示未声明，调用方回退静态映射
        'effort_json' => (string)($row['effort_json'] ?? ''),
        // thinking 注入覆盖（0跟随源/1注入/2不注入）：见 common/thinking-mode.php
        'thinking_mode' => (int)($row['thinking_mode'] ?? 0),
        // 模型能力（模块 A/D 消费，见 docs/MODEL_QUALITY_GUARD_DESIGN.md 8.4）。
        // 三态：NULL = 未知（禁止推断），0/1 = 明确的能力判定。
        'context_window'        => model_meta_int_or_null($row['context_window'] ?? null),
        'max_output_tokens'     => model_meta_int_or_null($row['max_output_tokens'] ?? null),
        'supports_tools'        => model_meta_tristate($row['supports_tools'] ?? null),
        'supports_parallel_tools' => model_meta_tristate($row['supports_parallel_tools'] ?? null),
        'supports_reasoning'    => model_meta_tristate($row['supports_reasoning'] ?? null),
        'context_mode'          => model_meta_tristate($row['context_mode'] ?? null),
        'input_budget_tokens'   => model_meta_int_or_null($row['input_budget_tokens'] ?? null),
    ];
}

/** 读取某源「未套目录覆盖」的原始 model_meta 行：保存时用它保留既有脚本分/备注 */
function model_meta_raw_for_source(int $sourceId): array
{
    if ($sourceId <= 0) { return []; }
    $stmt = db()->prepare('SELECT model_id, speed_ms, is_free, vision, coding, chat, speed_at, coding_ref, coding_ref_note, coding_ref_at, coding_manual, multiplier, effort_json, thinking_mode, context_window, max_output_tokens, supports_tools, supports_parallel_tools, supports_reasoning, context_mode, input_budget_tokens FROM model_meta WHERE source_id = ?');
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
        'INSERT INTO model_meta (source_id, model_id, speed_ms, is_free, vision, coding, chat, speed_at, coding_ref, coding_ref_note, coding_ref_at, coding_manual, multiplier, effort_json, thinking_mode, context_window, max_output_tokens, supports_tools, supports_parallel_tools, supports_reasoning, context_mode, input_budget_tokens)
         VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)'
    );
    foreach ($metaMap as $modelId => $m) {
        $modelId = trim((string)$modelId);
        // 与 abilities_expand_models 同口径：model_meta.model_id 是 varchar(191)，
        // 超长/非法的「模型名」不是合法 ID，直接跳过；否则 INSERT 会抛 1406 让整次保存 500。
        if ($modelId === '' || mb_strlen($modelId) > 191 || !is_array($m)) {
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
            // 思考档位声明：显式传了（数组或 JSON 字符串）就覆盖，没传则保留既有值
            'effort_json' => model_meta_effort_json($m['effort_json'] ?? null, $prev['effort_json'] ?? ''),
            // 模型级 thinking 开关：显式传了就用新值，没传则保留既有（0=跟随源）
            'thinking_mode' => thinking_mode_norm($m['thinking_mode'] ?? ($prev['thinking_mode'] ?? 0)),
            // 模型能力（8.4）：显式传了就用新值，没传则保留既有；显式传 null/空 -> NULL（未知）。
            // 必须用 array_key_exists 判断「有没有传」：用 ?? 会把显式 null 当成未传，
            // 前端「清空窗口」就永远清不掉（实测踩过）。
            'context_window'        => model_meta_int_or_null(model_meta_incoming($m, $prev, 'context_window')),
            'max_output_tokens'     => model_meta_int_or_null(model_meta_incoming($m, $prev, 'max_output_tokens')),
            'supports_tools'        => model_meta_tristate(model_meta_incoming($m, $prev, 'supports_tools')),
            'supports_parallel_tools' => model_meta_tristate(model_meta_incoming($m, $prev, 'supports_parallel_tools')),
            'supports_reasoning'    => model_meta_tristate(model_meta_incoming($m, $prev, 'supports_reasoning')),
            'context_mode'          => model_meta_tristate(model_meta_incoming($m, $prev, 'context_mode')),
            'input_budget_tokens'   => model_meta_int_or_null(model_meta_incoming($m, $prev, 'input_budget_tokens')),
        ];
        $stmt->execute([$sourceId, $modelId, $row['speed_ms'], $row['is_free'], $row['vision'],
            $row['coding'], $row['chat'], $row['speed_at'], $row['coding_ref'],
            $row['coding_ref_note'], $row['coding_ref_at'], $row['coding_manual'], $row['multiplier'],
            $row['effort_json'] === '' ? null : $row['effort_json'], $row['thinking_mode'],
            $row['context_window'], $row['max_output_tokens'], $row['supports_tools'],
            $row['supports_parallel_tools'], $row['supports_reasoning'],
            $row['context_mode'], $row['input_budget_tokens']]);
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
    $rows = db()->query('SELECT source_id, model_id, speed_ms, is_free, vision, coding, chat, speed_at, coding_ref, coding_ref_note, coding_ref_at, coding_manual, multiplier, effort_json, thinking_mode, context_window, max_output_tokens, supports_tools, supports_parallel_tools, supports_reasoning, context_mode, input_budget_tokens FROM model_meta')->fetchAll(PDO::FETCH_ASSOC);
    $out = [];
    foreach ($rows as $row) {
        $out[(int)$row['source_id']][$row['model_id']] =
            model_meta_with_catalog(model_meta_row($row), (string)$row['model_id'], $labels);
    }
    return $out;
}
