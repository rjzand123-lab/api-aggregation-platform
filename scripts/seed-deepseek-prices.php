<?php
/**
 * 费率基线：按 DeepSeek 官方人民币价（api-docs.deepseek.com/zh-cn/quick_start/pricing）
 * 为 DeepSeek 家族建立**唯一一条**全站精确规则，并清理会造成歧义的源级重复规则。
 *
 * 官方价（元/百万 token，括号内为折算到「元/千 token」即本站单价单位）：
 *   deepseek-flash（= DeepSeek-V4.1-Flash-1017；旧名 deepseek-v4-flash 同价）
 *     缓存命中  空闲 0.02(0.00002) / 高峰 0.04(0.00004)
 *     缓存未命中 空闲 1.00(0.001)   / 高峰 2.00(0.002)
 *     输出      空闲 4.00(0.004)   / 高峰 8.00(0.008)
 *   deepseek-v4-pro（= DeepSeek-V4-Pro-0813）
 *     缓存命中  空闲 0.15(0.00015) / 高峰 0.30(0.0003)
 *     缓存未命中 空闲 4.50(0.0045)  / 高峰 9.00(0.009)
 *     输出      空闲 13.5(0.0135)  / 高峰 27.0(0.027)
 *
 * 峰谷判定见 common/billing-peak.php：周一至周五 9-12、14-18（北京时间）为高峰。
 *
 * 幂等：按 model 全站唯一（source_id IS NULL）upsert；重复执行只更新价格。
 * 用法：php scripts/seed-deepseek-prices.php [--dry-run]
 */
declare(strict_types=1);

if (PHP_SAPI !== 'cli') {
    http_response_code(404);
    exit;
}

require_once dirname(__DIR__) . '/common/bootstrap.php';
// 规则名归一依赖（bootstrap 不加载 billing 家族，按需显式引入）
require_once dirname(__DIR__) . '/common/billing-model-canonical.php';

$dryRun = in_array('--dry-run', $GLOBALS['argv'] ?? [], true);

/** 官方价基线：model => [peak(入,出,缓存), offpeak(入,出,缓存)] */
$RULES = [
    'deepseek-flash' => [
        'peak'    => [0.002, 0.008, 0.00004],
        'offpeak' => [0.001, 0.004, 0.00002],
        'remark'  => 'DeepSeek 官方价 deepseek-flash(=V4.1-Flash-1017)：高峰 入2/出8/缓0.04，空闲 入1/出4/缓0.02 元每百万',
    ],
    'deepseek-v4-pro' => [
        'peak'    => [0.009, 0.027, 0.0003],
        'offpeak' => [0.0045, 0.0135, 0.00015],
        'remark'  => 'DeepSeek 官方价 deepseek-v4-pro(=V4-Pro-0813)：高峰 入9/出27/缓0.3，空闲 入4.5/出13.5/缓0.15 元每百万',
    ],
];

/** 应删除的重复/失效规则：源级 DeepSeek 规则会与全站规则并存导致「到底走哪条」的歧义 */
$DROP_BY_MODEL = ['deepseek-v4-flash', 'deepseek-v4-pro', 'DeepSeek-V4.1-Flash'];

echo $dryRun ? "== DRY-RUN（不写库）==\n" : "== 实际执行 ==\n";

$pdo = db();
if (!$dryRun) {
    $pdo->beginTransaction();
}

try {
    // 1) 清理源级重复规则（只删 DeepSeek 家族的，其它源级价不动）
    $deleted = [];
    foreach ($DROP_BY_MODEL as $m) {
        $st = $pdo->prepare('SELECT id, source_id, model FROM price_rules WHERE model = ? AND source_id IS NOT NULL');
        $st->execute([$m]);
        foreach ($st->fetchAll() as $r) {
            $deleted[] = $r;
            if (!$dryRun) {
                $pdo->prepare('DELETE FROM price_rules WHERE id = ?')->execute([$r['id']]);
            }
        }
    }
    printf("清理源级重复规则 %d 条：%s\n", count($deleted),
        $deleted ? implode(', ', array_map(fn($r) => "id={$r['id']}(源{$r['source_id']})", $deleted)) : '无');

    // 2) 全站精确规则 upsert
    foreach ($RULES as $model => $cfg) {
        [$pi, $po, $pc] = $cfg['peak'];
        [$oi, $oo, $oc] = $cfg['offpeak'];
        $st = $pdo->prepare('SELECT id FROM price_rules WHERE source_id IS NULL AND model = ?');
        $st->execute([$model]);
        $id = $st->fetchColumn();
        if ($id) {
            if (!$dryRun) {
                $pdo->prepare('UPDATE price_rules SET input_price=?, output_price=?, cached_price=?,
                    input_price_offpeak=?, output_price_offpeak=?, cached_price_offpeak=?,
                    enabled=1, remark=? WHERE id=?')
                    ->execute([$pi, $po, $pc, $oi, $oo, $oc, $cfg['remark'], $id]);
            }
            printf("更新 全站+%s (id=%s) 高峰 %s/%s/%s 空闲 %s/%s/%s\n", $model, $id, $pi, $po, $pc, $oi, $oo, $oc);
        } else {
            if (!$dryRun) {
                $pdo->prepare('INSERT INTO price_rules
                    (source_id, model, input_price, output_price, cached_price,
                     input_price_offpeak, output_price_offpeak, cached_price_offpeak, enabled, remark)
                    VALUES (NULL, ?, ?, ?, ?, ?, ?, ?, 1, ?)')
                    ->execute([$model, $pi, $po, $pc, $oi, $oo, $oc, $cfg['remark']]);
            }
            printf("新建 全站+%s 高峰 %s/%s/%s 空闲 %s/%s/%s\n", $model, $pi, $po, $pc, $oi, $oo, $oc);
        }
    }

    // 3) 已有其它规则的模型名归一（把 deepseek 旧写法改成规范名，避免命中不到）
    if (!$dryRun) {
        foreach ($pdo->query('SELECT id, model FROM price_rules WHERE source_id IS NULL')->fetchAll() as $r) {
            $canon = billing_model_canonical((string)$r['model']);
            if ($canon !== $r['model']) {
                $pdo->prepare('UPDATE price_rules SET model = ? WHERE id = ?')->execute([$canon, $r['id']]);
                printf("归一规则 id=%s 模型名 %s -> %s\n", $r['id'], $r['model'], $canon);
            }
        }
        $pdo->commit();
        echo "\n已提交。\n";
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
