<?php
/**
 * 后台费率路由：费率规则增删改查 + 余额拦截开关
 * 匹配优先级在 common/billing-helpers.php 的 billing_price()：
 *   源+精确模型(3) > 全站+精确模型(2) > 源+通配*(1) > 全站+通配*(0)
 * 峰谷：*_price_offpeak 为 NULL 表示该规则不分峰谷（沿用单价格式）；
 *   填了则空闲时段用该值（见 common/billing-peak.php）。
 */
declare(strict_types=1);

require_once __DIR__ . '/../../common/billing.php';
require_once __DIR__ . '/../../common/settings.php';

/** 校验并归一一条费率规则，返回可直接落库的字段数组 */
function billing_rule_input(array $b): array
{
    $sourceId = (int)($b['source_id'] ?? 0);
    $model = trim((string)($b['model'] ?? ''));
    if ($model === '') {
        $model = '*';
    }
    if (mb_strlen($model, 'UTF-8') > 100) { api_err('模型名过长'); }
    $prices = [];
    foreach (['input_price', 'output_price', 'cached_price'] as $f) {
        $v = round((float)($b[$f] ?? 0), 6);
        if ($v < 0 || $v > 100000) { api_err('单价须为 0 至 100000 之间的数字（元/每百万 token）'); }
        $prices[$f] = $v;
    }
    // 谷时价：未填写（空串/null）即 NULL = 该规则不分峰谷，保持向后兼容
    $offpeak = [];
    foreach (['input_price_offpeak', 'output_price_offpeak', 'cached_price_offpeak'] as $f) {
        $raw = $b[$f] ?? null;
        if ($raw === null || $raw === '') {
            $offpeak[$f] = null;
            continue;
        }
        $v = round((float)$raw, 6);
        if ($v < 0 || $v > 100000) { api_err('谷时单价须为 0 至 100000 之间的数字（元/每百万 token）'); }
        $offpeak[$f] = $v;
    }
    // 模型名归一：保证「同一模型的不同写法」落到同一条规则上（如 deepseek-v4-flash -> deepseek-flash）
    require_once __DIR__ . '/../../common/billing-model-canonical.php';
    $model = billing_model_canonical($model);
    return [
        'source_id' => $sourceId > 0 ? $sourceId : null,
        'model' => $model,
        'input_price' => $prices['input_price'],
        'output_price' => $prices['output_price'],
        'cached_price' => $prices['cached_price'],
        'input_price_offpeak' => $offpeak['input_price_offpeak'],
        'output_price_offpeak' => $offpeak['output_price_offpeak'],
        'cached_price_offpeak' => $offpeak['cached_price_offpeak'],
        'enabled' => (int)($b['enabled'] ?? 1) === 1 ? 1 : 0,
        'remark' => mb_substr(trim((string)($b['remark'] ?? '')), 0, 100, 'UTF-8'),
    ];
}

if ($route === 'price_list') {
    $rows = db()->query(
        'SELECT p.*, s.name AS source_name FROM price_rules p
         LEFT JOIN api_sources s ON s.id = p.source_id
         ORDER BY (p.source_id IS NULL) ASC, p.source_id ASC, p.model ASC'
    )->fetchAll();
    foreach ($rows as &$r) {
        $r['source_id'] = $r['source_id'] !== null ? (int)$r['source_id'] : null;
        $r['enabled'] = (int)$r['enabled'] === 1;
        foreach (['input_price', 'output_price', 'cached_price'] as $f) {
            $r[$f] = (float)$r[$f];
        }
        foreach (['input_price_offpeak', 'output_price_offpeak', 'cached_price_offpeak'] as $f) {
            $r[$f] = $r[$f] === null ? null : (float)$r[$f];
        }
    }
    unset($r);
    api_ok(['rules' => $rows, 'enforce' => billing_enforced() ? 1 : 0]);
}

if ($route === 'price_save') {
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $b = api_body();
    $id = (int)($b['id'] ?? 0);
    $r = billing_rule_input($b);
    $srcCond = $r['source_id'] === null ? 'source_id IS NULL' : 'source_id = ' . (int)$r['source_id'];
    $dup = db()->prepare("SELECT id FROM price_rules WHERE {$srcCond} AND model = ? AND id <> ? LIMIT 1");
    $dup->execute([$r['model'], $id]);
    if ($dup->fetch()) { api_err('同一范围下该模型的费率已存在，请直接修改原规则'); }

    if ($id > 0) {
        // MySQL 下「值没变化」的 UPDATE rowCount 也是 0，存在性必须单独查
        $has = db()->prepare('SELECT id FROM price_rules WHERE id = ?');
        $has->execute([$id]);
        if (!$has->fetch()) { api_err('规则不存在', 404); }
        db()->prepare(
            'UPDATE price_rules SET source_id=?, model=?, input_price=?, output_price=?, cached_price=?,
                input_price_offpeak=?, output_price_offpeak=?, cached_price_offpeak=?, enabled=?, remark=? WHERE id=?'
        )->execute([$r['source_id'], $r['model'], $r['input_price'], $r['output_price'], $r['cached_price'],
            $r['input_price_offpeak'], $r['output_price_offpeak'], $r['cached_price_offpeak'],
            $r['enabled'], $r['remark'], $id]);
        api_ok(['id' => $id]);
    }
    db()->prepare(
        'INSERT INTO price_rules (source_id, model, input_price, output_price, cached_price,
            input_price_offpeak, output_price_offpeak, cached_price_offpeak, enabled, remark)
         VALUES (?,?,?,?,?,?,?,?,?,?)'
    )->execute([$r['source_id'], $r['model'], $r['input_price'], $r['output_price'], $r['cached_price'],
        $r['input_price_offpeak'], $r['output_price_offpeak'], $r['cached_price_offpeak'],
        $r['enabled'], $r['remark']]);
    api_ok(['id' => (int)db()->lastInsertId()]);
}

if ($route === 'price_delete') {
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $id = (int)(api_body()['id'] ?? 0);
    if ($id <= 0) { api_err('规则 ID 无效'); }
    db()->prepare('DELETE FROM price_rules WHERE id = ?')->execute([$id]);
    api_ok(['deleted' => $id]);
}

if ($route === 'billing_switch') {
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $on = (int)(api_body()['enforce'] ?? 0) === 1 ? 1 : 0;
    setting_put('billing_enforce', (string)$on);
    api_ok(['enforce' => $on]);
}
