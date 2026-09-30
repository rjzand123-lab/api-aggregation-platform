<?php
/**
 * 模型级标签读写（model_meta 表）
 * 每个模型一行：速度(speed_ms)/免费(is_free)/多模态(vision)/编程(coding)/聊天(chat)
 * 编程参考分(coding_ref 0-100)：脚本按官方公开自述自动打分，≥阈值自动勾「编程」；
 * 人工填写过（coding_manual=1）则人工值优先，脚本不再覆盖。
 */
declare(strict_types=1);

/** 编程勾选阈值（settings 表，默认 65）：coding_ref ≥ 阈值 → 视为编程模型 */
function coding_ref_threshold(): int
{
    $stmt = db()->prepare('SELECT svalue FROM settings WHERE skey = ?');
    $stmt->execute(['coding_ref_threshold']);
    $v = (int)$stmt->fetchColumn();
    return ($v >= 10 && $v <= 100) ? $v : 65;
}

/** 取某源全部模型标签：model_id => [speed_ms,is_free,vision,coding,chat,speed_at,coding_ref,coding_ref_note,coding_ref_at,coding_manual] */
function model_meta_for_source(int $sourceId): array
{
    if ($sourceId <= 0) {
        return [];
    }
    $stmt = db()->prepare('SELECT model_id, speed_ms, is_free, vision, coding, chat, speed_at, coding_ref, coding_ref_note, coding_ref_at, coding_manual FROM model_meta WHERE source_id = ?');
    $stmt->execute([$sourceId]);
    $out = [];
    foreach ($stmt->fetchAll(PDO::FETCH_ASSOC) as $row) {
        $out[$row['model_id']] = [
            'speed_ms'        => (int)$row['speed_ms'],
            'is_free'         => (int)$row['is_free'],
            'vision'          => (int)$row['vision'],
            'coding'          => (int)$row['coding'],
            'chat'            => (int)$row['chat'],
            'speed_at'        => $row['speed_at'] ?? null,
            'coding_ref'      => (int)$row['coding_ref'],
            'coding_ref_note' => (string)$row['coding_ref_note'],
            'coding_ref_at'   => $row['coding_ref_at'] ?? null,
            'coding_manual'   => (int)$row['coding_manual'],
        ];
    }
    return $out;
}

/** 批量保存/覆盖某源的模型标签（全量替换：只处理传入的 model_id）
 * coding_ref 语义：前端显式填写数值 → 人工录入（记 coding_manual=1）；留空/未传 → 保留库中既有值。
 */
function model_meta_save(int $sourceId, array $metaMap): void
{
    if ($sourceId <= 0 || !$metaMap) {
        return;
    }
    // 先读出该源既有的 coding_ref（供未传入的模型保留）
    $existing = model_meta_for_source($sourceId);

    // 先清除该源全部旧标签，再按新数据插入（全量覆盖语义）
    db()->prepare('DELETE FROM model_meta WHERE source_id = ?')->execute([$sourceId]);
    $stmt = db()->prepare(
        'INSERT INTO model_meta (source_id, model_id, speed_ms, is_free, vision, coding, chat, speed_at, coding_ref, coding_ref_note, coding_ref_at, coding_manual)
         VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)'
    );
    foreach ($metaMap as $modelId => $m) {
        $modelId = trim((string)$modelId);
        if ($modelId === '') {
            continue;
        }
        $prev = $existing[$modelId] ?? null;
        // 编程参考分：前端显式填写（非空）→ 人工录入；否则保留既有值（脚本自动标注或历史人工值）
        $manualVal = isset($m['coding_ref']) && trim((string)$m['coding_ref']) !== '' ? (int)trim((string)$m['coding_ref']) : null;
        $isManual  = $manualVal !== null;
        $ref = $isManual ? max(0, min(100, $manualVal)) : (int)($prev['coding_ref'] ?? 0);
        if ($isManual) {
            $note = !empty($m['coding_ref_note']) ? trim((string)$m['coding_ref_note']) : ('人工录入 ' . date('Y-m-d'));
            $at   = date('Y-m-d H:i:s');
        } else {
            $note = !empty($m['coding_ref_note']) ? trim((string)$m['coding_ref_note']) : ($prev['coding_ref_note'] ?? '');
            $at   = !empty($m['coding_ref_at']) ? (string)$m['coding_ref_at'] : ($prev['coding_ref_at'] ?? null);
        }
        $stmt->execute([
            $sourceId,
            $modelId,
            max(0, (int)($m['speed_ms'] ?? 0)),
            (int)($m['is_free'] ?? 0) ? 1 : 0,
            (int)($m['vision'] ?? 0) ? 1 : 0,
            (int)($m['coding'] ?? 0) ? 1 : 0,
            (int)($m['chat'] ?? 1) ? 1 : 0,
            !empty($m['speed_at']) ? (string)$m['speed_at'] : ($prev['speed_at'] ?? null),
            $ref,
            $note,
            $at !== null && $at !== '' ? (string)$at : null,
            $isManual ? 1 : (int)($prev['coding_manual'] ?? 0),
        ]);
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

/** 取所有源的全部模型标签：source_id => (model_id => meta)，供 /v1/models 批量附加 */
function model_meta_all(): array
{
    $rows = db()->query('SELECT source_id, model_id, speed_ms, is_free, vision, coding, chat, speed_at, coding_ref, coding_ref_note, coding_ref_at, coding_manual FROM model_meta')->fetchAll(PDO::FETCH_ASSOC);
    $out = [];
    foreach ($rows as $row) {
        $out[(int)$row['source_id']][$row['model_id']] = [
            'speed_ms'        => (int)$row['speed_ms'],
            'is_free'         => (int)$row['is_free'],
            'vision'          => (int)$row['vision'],
            'coding'          => (int)$row['coding'],
            'chat'            => (int)$row['chat'],
            'speed_at'        => $row['speed_at'] ?? null,
            'coding_ref'      => (int)$row['coding_ref'],
            'coding_ref_note' => (string)$row['coding_ref_note'],
            'coding_ref_at'   => $row['coding_ref_at'] ?? null,
            'coding_manual'   => (int)$row['coding_manual'],
        ];
    }
    return $out;
}
