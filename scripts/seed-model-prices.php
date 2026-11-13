<?php
/**
 * 费率基线（补充）：为**所有启用源**的模型建立「全站+精确」规则，按厂商官方价。
 *
 * DeepSeek 家族已由 scripts/seed-deepseek-prices.php 配好（含峰谷），本脚本不重复处理。
 * 本脚本覆盖的是其余模型，依据如下（2026-11-13 实地抓取官方页面）：
 *
 *   智谱 GLM-5.3-Flash（docs.bigmodel.cn/cn/guide/start/pricing）
 *     输入 0.8 / 输出 2.8 / 缓存命中 0.23 元每百万 → 0.0008 / 0.0028 / 0.00023 元每千
 *     （无峰谷区分）
 *   小米 MiMo-V2.6-Flash（mimo.mi.com 首页价格卡）
 *     缓存命中 0.02 / 未命中 1 / 输出 2 元每百万 → 0.00002 / 0.001 / 0.002 元每千
 *     （注意：MiMo-V2.5 系列已于 2026.10.21 下线，旧规则 id=8/9 对应模型已失效）
 *   Agnes（agnes-ai.cn）：官网标注 Free Omni-Modal AI API → 0
 *   日日新 SenseNova（sensenova.cn/token-plan）：公测期完全免费，Free 档含 6.8 Flash Lite
 *     → 0（付费档「即将上线」，届时需更新）
 *   WorkBuddy 反代（源49）：订阅/免费额度制，无逐 token 官方价 → 0
 *
 * 幂等：按「全站 + 模型名」upsert。用法：php scripts/seed-model-prices.php [--dry-run]
 */
declare(strict_types=1);

if (PHP_SAPI !== 'cli') {
    http_response_code(404);
    exit;
}

require_once dirname(__DIR__) . '/common/bootstrap.php';
require_once dirname(__DIR__) . '/common/billing-model-canonical.php';

$dryRun = in_array('--dry-run', $GLOBALS['argv'] ?? [], true);

/**
 * model => [输入, 输出, 缓存命中] 元/千 token；remark 说明依据。
 * 全部为全站规则（source_id = NULL），即按模型计价、与具体渠道无关。
 */
$RULES = [
    'glm-5.3-flash' => [
        [0.0008, 0.0028, 0.00023],
        '智谱官方价 GLM-5.3-Flash：入0.8/出2.8/缓0.23 元每百万（无峰谷）',
    ],
    'mimo-v2.6-flash' => [
        [0.001, 0.002, 0.00002],
        '小米官方价 MiMo-V2.6-Flash：入1/出2/缓0.02 元每百万（无峰谷）',
    ],
    // 以下为上游免费档：按项目历史惯例取「参考价」而非 0
    // （见 price_rules_bak_20260909：glm-4.7-flash 标注「参考 glm-4-plus 定价」）
    'agnes-3.0-flash' => [
        [0.001, 0.002, 0.0001],
        'Agnes 官方标注 Free，按历史参考价计费（非 0）',
    ],
    'agnes-2.5-flash' => [
        [0.001, 0.002, 0.0001],
        'Agnes 官方标注 Free，按历史参考价计费（非 0）',
    ],
    'agnes-image-2.5-flash' => [
        [0.001, 0.002, 0.0001],
        'Agnes 官方标注 Free，按历史参考价计费（非 0）',
    ],
    'sensenova-6.8-flash-lite' => [
        [0.001, 0.002, 0.0001],
        '日日新公测免费，按历史参考价计费（非 0）；付费档上线后更新',
    ],
    'hy4free' => [
        [0.001, 0.002, 0.0001],
        'WorkBuddy 反代免费额度，按历史参考价计费（非 0）',
    ],
    'hy3' => [
        [0.001, 0.002, 0.0001],
        'WorkBuddy 反代额度制无逐 token 官方价，按历史参考价计费',
    ],
];

echo $dryRun ? "== DRY-RUN（不写库）==\n" : "== 实际执行 ==\n";

$pdo = db();
if (!$dryRun) {
    $pdo->beginTransaction();
}

try {
    foreach ($RULES as $model => [$p, $remark]) {
        [$ip, $op, $cp] = $p;
        $st = $pdo->prepare('SELECT id FROM price_rules WHERE source_id IS NULL AND model = ?');
        $st->execute([$model]);
        $id = $st->fetchColumn();
        if ($id) {
            if (!$dryRun) {
                // 谷时价置 NULL：这些厂商官方价不分峰谷
                $pdo->prepare('UPDATE price_rules SET input_price=?, output_price=?, cached_price=?,
                    input_price_offpeak=NULL, output_price_offpeak=NULL, cached_price_offpeak=NULL,
                    enabled=1, remark=? WHERE id=?')
                    ->execute([$ip, $op, $cp, $remark, $id]);
            }
            printf("更新 全站+%-26s id=%-3s %s / %s / %s\n", $model, $id, $ip, $op, $cp);
        } else {
            if (!$dryRun) {
                $pdo->prepare('INSERT INTO price_rules (source_id, model, input_price, output_price, cached_price, enabled, remark)
                    VALUES (NULL, ?, ?, ?, ?, 1, ?)')
                    ->execute([$model, $ip, $op, $cp, $remark]);
            }
            printf("新建 全站+%-26s        %s / %s / %s\n", $model, $ip, $op, $cp);
        }
    }

    // 清理已下线模型的旧规则：MiMo-V2.5 系列 2026.10.21 官方下线
    if (!$dryRun) {
        $st = $pdo->query("SELECT id, model FROM price_rules WHERE model IN ('MiMo-V2.5-Pro','MiMo-V2.5-Pro-UltraSpeed')");
        foreach ($st->fetchAll() as $r) {
            $pdo->prepare('DELETE FROM price_rules WHERE id = ?')->execute([$r['id']]);
            printf("删除失效规则 id=%s（%s，官方已下线）\n", $r['id'], $r['model']);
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
