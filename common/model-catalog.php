<?php
/**
 * 模型目录（全局一等对象）
 * model_catalog=对外模型清单（一行一个裸模型名，唯一）；model_aliases=旧对外 ID 兼容映射。
 * 由 migrate.php 第 31 步建表后经 model_catalog_backfill() 从 api_sources.models + model_meta 回填。
 * 安全：表名列名均为代码内固定常量，外部值全部参数化绑定。
 */
declare(strict_types=1);

require_once __DIR__ . '/model-tiers.php';

/** 全量目录：[model_name => row]，含全部列 + capabilities_arr（已 json_decode） */
function model_catalog_all(): array
{
    $out = [];
    foreach (db()->query('SELECT * FROM model_catalog ORDER BY sort ASC, model_name ASC')->fetchAll() as $row) {
        $cap = json_decode((string)($row['capabilities'] ?? ''), true);
        $row['capabilities_arr'] = is_array($cap) ? $cap : [];
        $out[(string)$row['model_name']] = $row;
    }
    return $out;
}

/** 别名映射：[alias => model_name] */
function model_catalog_alias_map(): array
{
    $out = [];
    foreach (db()->query('SELECT alias, model_name FROM model_aliases')->fetchAll() as $row) {
        $out[(string)$row['alias']] = (string)$row['model_name'];
    }
    return $out;
}

/**
 * 扫 api_sources 全部行（含停用）的上游模型名；'*'=透传任意模型，跳过并计 skipped。
 * @return array{0:string[],1:int}
 */
function model_catalog_source_models(): array
{
    $names = []; $skipped = 0;
    foreach (db()->query('SELECT models FROM api_sources')->fetchAll() as $row) {
        $list = json_decode((string)$row['models'], true);
        if (!is_array($list)) { $skipped++; continue; } // 坏 JSON 计一条
        foreach ($list as $name) {
            $name = is_string($name) ? trim($name) : '';
            if ($name === '' || $name === '*' || strlen($name) > 191) { $skipped++; continue; }
            $names[$name] = $name; // 键去重；值保留字符串（纯数字名不会变 int）
        }
    }
    return [array_values($names), $skipped];
}

/** 为单个模型生成别名（档位前缀 10 种 + 族前缀，INSERT IGNORE 幂等），返回条数 */
function model_catalog_insert_aliases(string $name, ?PDOStatement $stmt = null): int
{
    $prefixes = ['free', 'mid', 'high', 'paid', 'standard', 'premium', '免费', '中等', '高级', '付费', family_prefix_for_model($name)];
    $stmt ??= db()->prepare('INSERT IGNORE INTO model_aliases (alias, model_name) VALUES (?, ?)');
    $n = 0;
    foreach (array_unique($prefixes) as $prefix) {
        $alias = $prefix . '/' . $name;
        if ($prefix === '' || mb_strlen($alias) > 191) { continue; }
        $stmt->execute([$alias, $name]);
        $n++;
    }
    return $n;
}

/** 把 model_meta 聚合标签（同模型多源取 MAX）写回目录；只更新目录已有行 */
function model_catalog_sync_meta(): int
{
    $rows = db()->query('SELECT model_id, MAX(is_free) AS is_free, MAX(coding_ref) AS coding_ref, MAX(coding_manual) AS coding_manual, MAX(vision) AS vision FROM model_meta GROUP BY model_id')->fetchAll();
    $sel = db()->prepare('SELECT capabilities FROM model_catalog WHERE model_name = ?');
    $upd = db()->prepare('UPDATE model_catalog SET is_free = ?, coding_ref = ?, coding_manual = ?, capabilities = ? WHERE model_name = ?');
    $n = 0;
    foreach ($rows as $m) {
        $name = (string)$m['model_id'];
        $sel->execute([$name]);
        $cap = $sel->fetchColumn();
        if ($cap === false) { continue; } // 目录无此模型，不凭空建行
        $arr = json_decode((string)$cap, true);
        $arr = is_array($arr) ? $arr : [];
        $arr['vision'] = ((int)$m['vision'] === 1); // 只覆盖 vision，保留其他能力键
        $upd->execute([(int)$m['is_free'] === 1 ? 1 : 0, max(0, min(100, (int)$m['coding_ref'])),
            (int)$m['coding_manual'] === 1 ? 1 : 0, json_encode($arr, JSON_UNESCAPED_UNICODE), $name]);
        $n++;
    }
    return $n;
}

/**
 * 幂等回填：扫全部源（含停用）→ INSERT IGNORE 建目录行 → 生成别名 → 写回标签。
 * 整体一个事务，出错回滚；重复执行不新增行，返回值稳定。@return array{models:int,aliases:int,skipped:int}
 */
function model_catalog_backfill(): array
{
    [$names, $skipped] = model_catalog_source_models();
    $pdo = db(); $pdo->beginTransaction();
    try {
        $ins = $pdo->prepare('INSERT IGNORE INTO model_catalog (model_name, upstream_name, status) VALUES (?, ?, 1)');
        $aliasStmt = $pdo->prepare('INSERT IGNORE INTO model_aliases (alias, model_name) VALUES (?, ?)');
        $aliases = 0;
        foreach ($names as $name) {
            $ins->execute([$name, $name]); // upstream_name 默认同 model_name（空=同名）
            $aliases += model_catalog_insert_aliases($name, $aliasStmt);
        }
        model_catalog_sync_meta();
        $pdo->commit();
    } catch (\Throwable $e) {
        if ($pdo->inTransaction()) { $pdo->rollBack(); }
        error_log('model_catalog_backfill 失败：' . $e->getMessage());
        throw $e;
    }
    return ['models' => count($names), 'aliases' => $aliases, 'skipped' => $skipped];
}


/** 白名单列值规范化：整数强转、字符串按列宽截断（防 1406）；capabilities 数组编码 JSON */
function model_catalog_col_value(string $col, mixed $v): int|string|null
{
    if ($col === 'capabilities') {
        if (is_array($v)) { return json_encode($v, JSON_UNESCAPED_UNICODE); }
        return trim((string)$v) === '' ? null : (string)$v;
    }
    return match ($col) {
        'status'      => ((int)$v) === 1 ? 1 : 0,
        'context_len' => max(0, (int)$v),
        'sort'        => (int)$v,
        'vendor'      => mb_substr((string)$v, 0, 64),
        'tags'        => mb_substr((string)$v, 0, 255),
        default       => mb_substr((string)$v, 0, 191),
    };
}

/** 按 model_name 新增/更新：已存在只更新 status/tags/upstream_name/sort/vendor/context_len；
 *  不存在时额外接受 capabilities/is_free/coding_ref/coding_manual。 */
function model_catalog_upsert(array $row): void
{
    $name = trim((string)($row['model_name'] ?? ''));
    if ($name === '' || mb_strlen($name) > 191) { return; }
    $stmt = db()->prepare('SELECT id FROM model_catalog WHERE model_name = ?');
    $stmt->execute([$name]);
    $exists = $stmt->fetchColumn() !== false;
    $cols = ['status', 'tags', 'upstream_name', 'sort', 'vendor', 'context_len'];
    if (!$exists) { $cols = array_merge($cols, ['capabilities', 'is_free', 'coding_ref', 'coding_manual']); }
    $sets = []; $vals = [];
    foreach ($cols as $col) {
        if (!array_key_exists($col, $row)) { continue; }
        $sets[] = "`$col` = ?"; // 列名取自上方固定白名单，无外部输入
        $vals[] = model_catalog_col_value($col, $row[$col]);
    }
    if ($exists) {
        if (!$sets) { return; }
        $vals[] = $name;
        db()->prepare('UPDATE model_catalog SET ' . implode(', ', $sets) . ' WHERE model_name = ?')->execute($vals);
        return;
    }
    db()->prepare('INSERT INTO model_catalog SET `model_name` = ?' . ($sets ? ', ' . implode(', ', $sets) : ''))
        ->execute(array_merge([$name], $vals));
}

/** 设置模型可见状态（1=可见 0=隐藏）；模型不存在时不做任何事 */
function model_catalog_set_status(string $model_name, int $status): void
{
    db()->prepare('UPDATE model_catalog SET status = ? WHERE model_name = ?')->execute([$status === 1 ? 1 : 0, trim($model_name)]);
}
