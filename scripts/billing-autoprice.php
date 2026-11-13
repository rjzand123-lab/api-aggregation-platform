<?php
/**
 * 自动定价：为「没有专属价」的模型按家族参考价生成费率规则。
 *
 * 解决什么：新增上游渠道/模型后，若忘记在费率页配价，所有调用会落到
 * 「全站+通配」兜底价——既不反映真实成本，也要人工逐条补。
 * 本脚本扫描所有**启用源**声明的模型，找出还没有专属规则的，按
 * common/billing-family-price.php 的家族参考价自动建一条「全站+精确」规则。
 *
 * 说明：
 *   - 只处理启用源里的模型（停用源不产生流量，不占用规则名额）
 *   - 已存在专属规则的模型跳过（人工配的价优先，绝不覆盖）
 *   - 家族也命中不到时跳过并列出，由人工决定（不擅自套兜底价入库）
 *   - 幂等：重复执行不会重复建规则
 *
 * 用法：
 *   php scripts/billing-autoprice.php --dry-run   # 只列出将做什么
 *   php scripts/billing-autoprice.php             # 实际写入
 */
declare(strict_types=1);

if (PHP_SAPI !== 'cli') {
    http_response_code(404);
    exit;
}

require_once dirname(__DIR__) . '/common/bootstrap.php';
require_once dirname(__DIR__) . '/common/billing-model-canonical.php';
require_once dirname(__DIR__) . '/common/billing-family-price.php';

$dryRun = in_array('--dry-run', $GLOBALS['argv'] ?? [], true);

echo $dryRun ? "== DRY-RUN（不写库）==\n" : "== 实际执行 ==\n";

// 1) 收集所有启用源声明的模型（归一后去重，保留首次出现的原始写法）
$models = [];
foreach (db()->query('SELECT id, name, models FROM api_sources WHERE status = 1 ORDER BY id')->fetchAll() as $s) {
    $list = json_decode((string)($s['models'] ?? ''), true);
    if (!is_array($list)) {
        continue;
    }
    foreach ($list as $m) {
        $m = trim((string)$m);
        if ($m === '' || $m === '*') {
            continue;
        }
        $canon = billing_model_canonical($m);
        if (!isset($models[$canon])) {
            $models[$canon] = ['raw' => $m, 'src' => (int)$s['id']];
        }
    }
}

// 2) 已有专属价（全站精确）的模型
$priced = [];
foreach (db()->query('SELECT model FROM price_rules WHERE source_id IS NULL')->fetchAll(PDO::FETCH_COLUMN) as $m) {
    $priced[(string)$m] = true;
}

$todo = [];
$noFamily = [];
foreach ($models as $canon => $info) {
    if (isset($priced[$canon])) {
        continue;
    }
    $fam = billing_family_price($canon);
    if ($fam === null) {
        $noFamily[] = "{$canon}（源{$info['src']}，原写法 {$info['raw']}）";
        continue;
    }
    $todo[] = [$canon, $fam, billing_family_note($canon), $info];
}

printf("启用源模型（归一后）: %d 个；已有专属价: %d 个；待自动定价: %d 个\n\n",
    count($models), count($priced), count($todo));

if ($noFamily) {
    echo "以下模型命中不到家族，需人工定价（未处理）:\n";
    foreach ($noFamily as $x) {
        echo "  - {$x}\n";
    }
    echo "\n";
}

if (!$todo) {
    echo "没有需要自动定价的模型。\n";
    exit(0);
}

$pdo = db();
if (!$dryRun) {
    $pdo->beginTransaction();
}
try {
    foreach ($todo as [$canon, $fam, $note, $info]) {
        [$ip, $op, $cp] = $fam;
        if (!$dryRun) {
            $pdo->prepare('INSERT INTO price_rules (source_id, model, input_price, output_price, cached_price, enabled, remark)
                VALUES (NULL, ?, ?, ?, ?, 1, ?)')
                ->execute([$canon, $ip, $op, $cp, '自动定价：' . ($note !== '' ? $note : '家族参考价')]);
        }
        printf("  %-34s %s / %s / %s   [%s]\n", $canon, $ip, $op, $cp, $note !== '' ? $note : '家族参考价');
    }
    if (!$dryRun) {
        $pdo->commit();
        printf("\n已提交 %d 条自动定价规则。\n", count($todo));
    } else {
        echo "\nDRY-RUN 结束，未写库。\n";
    }
} catch (Throwable $e) {
    if (!$dryRun && $pdo->inTransaction()) {
        $pdo->rollBack();
    }
    fwrite(STDERR, "失败已回滚：" . $e->getMessage() . "\n");
    exit(1);
}
