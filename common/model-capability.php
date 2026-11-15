<?php
/**
 * 模型能力读取（三态：NULL=未知 / 0=不支持 / 1=支持）
 *
 * 对应设计：docs/MODEL_QUALITY_GUARD_DESIGN.md 8.4 节（能力配置载体 = model_meta，不新建表）
 * 与第 10.2 节（读取策略：沿用 model_meta 已有的按源读取）。
 *
 * 为什么单独一个文件：能力列被模块 D（参数分级）与模块 A（上下文预算）同时消费，
 * 而 common/model-meta.php 是「标签」域（/v1/models 展示用，字段多、还带目录合并），
 * 在请求路径上把它整套拉进来成本不划算。这里只取需要的几列：
 *   context_window / max_output_tokens / supports_tools / supports_parallel_tools /
 *   supports_reasoning / context_mode / input_budget_tokens
 *
 * 三条约定：
 *   1. **未知就是未知**：列不存在、行不存在、值为 NULL → 返回 null，绝不推断；
 *   2. 单次请求内按 (source_id, model_id) 缓存，最多一次查询（换源重试时按新源再查一次）；
 *   3. 任何 DB 异常都降级为 null（等价「未知」→ 走最保守路径），不打断请求。
 *
 * 关联：common/model-meta.php（同表标签域读写）、common/context-budget.php（消费方）、
 *       common/param-profile.php（消费方）、common/migrate-quality.php（建列）。
 */
declare(strict_types=1);

/** 允许读取的能力列白名单：拼写只能是这几个，避免把任意列名拼进 SQL */
function model_capability_columns(): array
{
    return [
        'context_window', 'max_output_tokens', 'supports_tools',
        'supports_parallel_tools', 'supports_reasoning',
        'context_mode', 'input_budget_tokens',
    ];
}

/**
 * 取某源某模型的整行能力（含 NULL=未知）；列未迁移/查不到时返回空数组。
 * @return array<string,int|null>
 */
function model_capability_row(int $sourceId, string $modelId): array
{
    static $cache = [];
    if ($sourceId <= 0 || $modelId === '') {
        return [];
    }
    $ck = $sourceId . '|' . $modelId;
    if (array_key_exists($ck, $cache)) {
        return $cache[$ck];
    }
    try {
        $cols = implode(', ', model_capability_columns());
        $stmt = db()->prepare('SELECT ' . $cols . ' FROM model_meta WHERE source_id = ? AND model_id = ? LIMIT 1');
        $stmt->execute([$sourceId, $modelId]);
        $row = $stmt->fetch();
        $cache[$ck] = is_array($row) ? $row : [];
    } catch (Throwable $e) {
        // 列未迁移（老库直接访问）或表缺失：全部按「未知」处理，走最保守路径
        $cache[$ck] = [];
    }
    return $cache[$ck];
}

/**
 * 单个能力值：null=未知，其余按整数返回。
 * @param string $col model_capability_columns() 中的列名
 */
function model_capability(int $sourceId, string $modelId, string $col): ?int
{
    if (!in_array($col, model_capability_columns(), true)) {
        return null;
    }
    $row = model_capability_row($sourceId, $modelId);
    if (!isset($row[$col]) || $row[$col] === null || $row[$col] === '') {
        return null;
    }
    return (int)$row[$col];
}

/**
 * 模型的三态布尔能力（NULL 未知 / 0 否 / 1 是）。
 * 与 model_capability() 同义，仅为调用方语义更清楚。
 */
function model_supports(int $sourceId, string $modelId, string $kind): ?bool
{
    $v = model_capability($sourceId, $modelId, 'supports_' . $kind);
    return $v === null ? null : $v === 1;
}

/** 整数或 NULL（0 也是合法值，不能用 empty 判断） */
function model_meta_int_or_null(mixed $v): ?int
{
    return ($v === null || $v === '') ? null : (int)$v;
}

/**
 * 取「本次提交值 / 既有值」：显式传了（哪怕传的是 null/空串）就用提交值，否则沿用既有。
 * 与 ?? 的区别正是「显式清空」能生效。
 */
function model_meta_incoming(array $m, ?array $prev, string $key): mixed
{
    if (array_key_exists($key, $m)) {
        return $m[$key];
    }
    return $prev[$key] ?? null;
}

/** 三态值归一：NULL/'' = 未知；其余只认 0/1/2（越界按未知处理，绝不瞎猜） */
function model_meta_tristate(mixed $v): ?int
{
    if ($v === null || $v === '') {
        return null;
    }
    $n = (int)$v;
    return in_array($n, [0, 1, 2], true) ? $n : null;
}

/** 倍率归一：null/''/非数字 → NULL；否则 max(0, round(v,4))（0 是合法倍率，不能当空值） */
function model_meta_multiplier(mixed $v): ?float
{
    return (is_int($v) || is_float($v) || (is_string($v) && is_numeric(trim($v))))
        ? round(max(0.0, (float)$v), 4) : null;
}
