<?php
/**
 * 迁移步骤 46：费率单价口径由「元/千 token」换算为「元/每百万 token」
 *
 * 背景：厂商官方报价几乎都以「元/百万 token」给出（如 DeepSeek Flash 输入 2 元/百万），
 *       本站历史存「元/千 token」（= 官方价 / 1000，数量级 0.002 这种），
 *       录价、对账时每次都要心算 ×1000，极易填错 1000 倍。
 *       2026-11-15 起全站统一为「元/每百万 token」：库里数值 ×1000，
 *       计价除数由 1000 改为 BILLING_TOKENS_PER_UNIT（见 common/billing-helpers.php）。
 *
 * 幂等：用 settings.billing_unit_per_million 做一次性标记。
 *       绝不靠「数值大小」判断是否已换算（0 价规则无法区分，重复执行会把价格放大 1000 倍）。
 *       标记写入与换算在同一事务内，失败整体回滚，不会出现「标记已写但数没换完」。
 *
 * 兼容：换算前的历史流水（balance_logs.amount）已按旧口径落账，属于既成事实，不回算；
 *       余额展示与对账逻辑不变（金额单位始终是「元」，只有单价分母变了）。
 *
 * 关联：common/billing-helpers.php（计价）、api/admin-routes/prices.php（录入校验）、
 *       static/js/admin-prices.js（费率页）、index.html（首页价格表）、api/public.php（公开价目）。
 */
declare(strict_types=1);

/** 换算标记的 settings 键（值为 '1' 表示已完成百万口径换算） */
function migrate_price_unit_key(): string
{
    return 'billing_unit_per_million';
}

/** 步骤 46：price_rules 全部单价 ×1000（元/千 → 元/百万），只执行一次 */
function migrate_price_unit_per_million(): void
{
    if (!db_has_table('price_rules') || !db_has_table('settings')) {
        return; // 安装早期表可能还没建，下次迁移再处理
    }
    $done = db()->prepare('SELECT svalue FROM settings WHERE skey = ? LIMIT 1');
    $done->execute([migrate_price_unit_key()]);
    if ($done->fetchColumn() === '1') {
        return; // 已换算过：重复执行会把价格放大到 1000 倍
    }

    $pdo = db();
    // 先看有没有需要换算的行：空表（全新安装，schema 默认价已是百万口径）只写标记
    $cols = ['input_price', 'output_price', 'cached_price',
             'input_price_offpeak', 'output_price_offpeak', 'cached_price_offpeak'];
    try {
        $pdo->beginTransaction();
        // 逐列 UPDATE 而非整表重建：DECIMAL(12,6) 上限 999999.999999，
        // 百万口径下最大官方价（如 27 元/百万）远低于上限，不会溢出。
        $set = implode(', ', array_map(fn($c) => "$c = $c * 1000", $cols));
        $pdo->prepare("UPDATE price_rules SET $set")->execute();
        // 标记与换算同一事务：要么都成功，要么都回滚，避免半换算
        $pdo->prepare('INSERT INTO settings (skey, svalue) VALUES (?, ?) ON DUPLICATE KEY UPDATE svalue = VALUES(svalue)')
            ->execute([migrate_price_unit_key(), '1']);
        $pdo->commit();
    } catch (Throwable $e) {
        if ($pdo->inTransaction()) {
            $pdo->rollBack();
        }
        // 换算失败不阻塞启动：下次迁移版本检测仍会重试（标记未写入）
        throw $e;
    }
}
