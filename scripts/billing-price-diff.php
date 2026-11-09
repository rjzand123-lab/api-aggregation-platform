<?php
/**
 * 定价规则选价对比（旧逻辑 vs 新逻辑）—— Step B 验证脚本，只读生产数据。
 *
 * 用法：php scripts/billing-price-diff.php [--demo]
 *   默认：遍历全库 (source_id, model) 组合，对比旧打分「源*2 + 精确*2」与新打分
 *         「源*1 + 精确*2」（即 3=源精确 > 2=全站精确 > 1=源通配 > 0=全站通配）选中的规则。
 *   --demo：事务内临时插入分层演示规则，用线上 billing_price() 实跑对比后整体回滚，
 *         证明「源通配遮蔽全站精确」的旧缺陷已修复，且生产数据未变。
 * 关联：common/billing-helpers.php（billing_price / billing_cost）。
 */
declare(strict_types=1);

if (PHP_SAPI !== 'cli') {
    fwrite(STDERR, "仅支持命令行运行\n");
    exit(1);
}

$GLOBALS['config'] = require __DIR__ . '/../common/config.php';
require_once __DIR__ . '/../common/db.php';
require_once __DIR__ . '/../common/source-cache.php';   // db_has_table()
require_once __DIR__ . '/../common/billing-helpers.php'; // 线上 billing_price()

/** 全部启用规则（id 升序：同分取小 id，与 ORDER BY id ASC 一致） */
function diff_rules(): array
{
    return db()->query('SELECT id, source_id, model, input_price, output_price FROM price_rules WHERE enabled = 1 ORDER BY id ASC')->fetchAll(PDO::FETCH_ASSOC);
}

/** 旧公式（改动前）：(源非空)*2 + (模型非*)*2；rules 已按 id 升序，先到者即同分胜者 */
function diff_old_pick(array $rules, int $sourceId, string $model): ?array
{
    $best = null;
    $bestScore = -1;
    foreach ($rules as $r) {
        $sid = $r['source_id'] === null ? null : (int)$r['source_id'];
        if ($sid !== null && $sid !== $sourceId) {
            continue;
        }
        $rm = (string)$r['model'];
        // 与 SQL 一致：库表排序规则不区分大小写，旧逻辑参考实现也按小写比对
        if ($rm !== '*' && mb_strtolower($rm) !== mb_strtolower($model)) {
            continue;
        }
        $score = ($sid !== null ? 2 : 0) + ($rm !== '*' ? 2 : 0);
        if ($score > $bestScore) {
            $best = $r;
            $bestScore = $score;
        }
    }
    return $best;
}

/** 新公式胜者：SQL 与 billing_price 完全一致（多选 id，仅用于展示规则 id），供交叉校验用 */
function diff_new_pick(int $sourceId, string $model): ?array
{
    $stmt = db()->prepare(
        "SELECT id, source_id, model, input_price, output_price, (source_id IS NOT NULL) * 1 + (model <> '*') * 2 AS score
         FROM price_rules
         WHERE enabled = 1 AND (source_id = ? OR source_id IS NULL) AND (model = ? OR model = '*')
         ORDER BY score DESC, id ASC LIMIT 1"
    );
    $stmt->execute([$sourceId, $model]);
    $row = $stmt->fetch();
    return $row ?: null;
}

/** 规则一行描述：id(作用域/模型 单价) */
function diff_label(?array $r): string
{
    if ($r === null) {
        return '(无)';
    }
    $scope = $r['source_id'] === null ? '全站' : ('源' . $r['source_id']);
    return sprintf('#%d[%s/%s %s/%s]', $r['id'], $scope, $r['model'], $r['input_price'], $r['output_price']);
}

/** 全库待比对组合：源（api_sources ∪ 规则里的源）× 模型（目录 ∪ 标签 ∪ 规则里的精确模型） */
function diff_combos(): array
{
    $sources = array_map('intval', db()->query('SELECT id FROM api_sources')->fetchAll(PDO::FETCH_COLUMN));
    $models = array_map('strval', db()->query('SELECT model_name FROM model_catalog')->fetchAll(PDO::FETCH_COLUMN));
    $models = array_merge($models, array_map('strval', db()->query('SELECT DISTINCT model_id FROM model_meta')->fetchAll(PDO::FETCH_COLUMN)));
    foreach (diff_rules() as $r) {
        if ($r['source_id'] !== null) {
            $sources[] = (int)$r['source_id'];
        }
        if ((string)$r['model'] !== '*') {
            $models[] = (string)$r['model'];
        }
    }
    $out = [];
    foreach (array_unique($sources) as $sid) {
        foreach (array_unique($models) as $m) {
            if ($m !== '' && $m !== '*') {
                $out[] = [(int)$sid, $m];
            }
        }
    }
    return $out;
}

/** 生产数据对比：打印发生变化的组合，返回 [检查数, 变化数, 校验失败数] */
function diff_scan(): array
{
    $rules = diff_rules();
    $combos = diff_combos();
    $changed = 0;
    $mismatch = 0;
    echo '生产数据：规则 ' . count($rules) . ' 条，组合 ' . count($combos) . " 个\n";
    foreach ($combos as [$sid, $model]) {
        $old = diff_old_pick($rules, $sid, $model);
        $new = diff_new_pick($sid, $model);
        if ((int)($old['id'] ?? 0) === (int)($new['id'] ?? 0)) {
            continue;
        }
        $live = billing_price($sid, $model); // 线上函数实跑，校验脚本 SQL 未走样
        if ($live === null || (string)$live['input_price'] !== (string)$new['input_price']) {
            $mismatch++;
            echo "  !! 交叉校验失败：源{$sid}/{$model}\n";
        }
        $changed++;
        echo "  源{$sid} 模型 {$model}：" . diff_label($old) . ' → ' . diff_label($new) . "\n";
    }
    return [count($combos), $changed, $mismatch];
}

/** 事务内插入 4 条分层规则 → 用线上 billing_price() 对比 → 整体回滚 */
function diff_demo(): void
{
    $pdo = db();
    $before = (int)$pdo->query('SELECT COUNT(*) FROM price_rules')->fetchColumn();
    $sid = (int)$pdo->query('SELECT COALESCE(MAX(id), 0) + 10000 FROM api_sources')->fetchColumn();
    $pdo->beginTransaction();
    try {
        $ins = $pdo->prepare('INSERT INTO price_rules (source_id, model, input_price, output_price, cached_price, enabled, remark) VALUES (?, ?, ?, ?, ?, 1, ?)');
        // 关键：源通配先插（id 更小），旧逻辑同分时它会抢先，遮蔽后面插入的全站精确价
        $ins->execute([$sid, '*', '9.000000', '9.000000', '9.000000', 'diff-demo 源通配']);
        $ins->execute([null, 'demo-a', '2.000000', '2.000000', '2.000000', 'diff-demo 全站精确']);
        $ins->execute([$sid, 'demo-b', '3.000000', '3.000000', '3.000000', 'diff-demo 源精确']);
        $ins->execute([null, '*', '1.000000', '1.000000', '1.000000', 'diff-demo 全站通配']);

        echo "\n演示规则（事务内临时插入，合成源 id={$sid}）：\n";
        foreach (diff_rules() as $r) {
            if (str_starts_with((string)$r['model'], 'demo-') || (int)$r['source_id'] === $sid) {
                echo '  ' . diff_label($r) . "\n";
            }
        }
        $rules = diff_rules();
        echo "\n组合对比（旧 → 新，线上 billing_price() 实跑）：\n";
        $cases = [
            [$sid, 'demo-a', '源通配(低id) 遮蔽 全站精确：旧选源通配，新选全站精确'],
            [$sid, 'demo-b', '源精确价最高：新旧都选源精确，不应变化'],
            [$sid, 'demo-c', '仅源通配 vs 全站通配：新旧都选源通配，不应变化'],
            [1, 'demo-a', '非命中的其他源：只有全站精确，新旧一致'],
        ];
        foreach ($cases as [$caseSid, $caseModel, $why]) {
            $old = diff_old_pick($rules, $caseSid, $caseModel);
            $live = billing_price($caseSid, $caseModel);
            $newId = $live === null ? null : diff_new_pick($caseSid, $caseModel);
            echo sprintf("  源%-6s %-7s 旧 %-28s 新 %-28s %s\n", $caseSid, $caseModel,
                diff_label($old), diff_label($newId), $why);
        }
    } finally {
        $pdo->rollBack();
    }
    $after = (int)$pdo->query('SELECT COUNT(*) FROM price_rules')->fetchColumn();
    $left = (int)$pdo->query("SELECT COUNT(*) FROM price_rules WHERE model LIKE 'demo-%'")->fetchColumn();
    echo "\n已回滚：规则数 前={$before} 后={$after}，残留演示规则={$left} → 生产数据未变\n";
}

echo "== billing_price 选价对比（旧计分 vs 新计分） ==\n";
[$total, $changed, $mismatch] = diff_scan();
echo "合计：检查 {$total} 组，发生变化的组合 {$changed} 组，交叉校验失败 {$mismatch} 组\n";
if (in_array('--demo', $argv, true)) {
    diff_demo();
} else {
    echo "（加 --demo 可在事务内插入演示规则验证分层逻辑，跑完自动回滚）\n";
}
