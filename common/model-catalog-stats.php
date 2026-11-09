<?php
/**
 * 模型目录 · 统计层（管理后台「模型管理」页专用）
 * 职责：把 model_catalog / api_sources / price_rules / request_logs 聚合为一行一模型的视图：
 *   渠道绑定（启用数/总数/明细）、定价（专属价 / 源级价 / 全站默认价）、近 30 天请求数。
 * 依赖：common/model-catalog.php（目录行）。
 * 说明：定价三态分开返回，是因为本项目 price_rules 以「源+模型」为主，
 *      全站精确模型价很少——只看 price 会把「在吃默认价」误判成「未定价」。
 */
declare(strict_types=1);

require_once __DIR__ . '/model-catalog.php';

/** 取全站默认价（price_rules 里 source_id IS NULL 且 model='*' 的那条，未启用则 null） */
function model_catalog_default_price(): ?array
{
    $row = db()->query("SELECT input_price, output_price, cached_price FROM price_rules
        WHERE source_id IS NULL AND model = '*' AND enabled = 1 ORDER BY id ASC LIMIT 1")->fetch();
    if (!$row) {
        return null;
    }
    return ['input_price' => (float)$row['input_price'], 'output_price' => (float)$row['output_price'],
        'cached_price' => (float)$row['cached_price']];
}

/** 全站精确模型价：[model_name => 价格]（source_id IS NULL 且 model<>'*'） */
function model_catalog_global_prices(): array
{
    $out = [];
    foreach (db()->query("SELECT model, input_price, output_price, cached_price FROM price_rules
        WHERE source_id IS NULL AND model <> '*' AND enabled = 1 ORDER BY id ASC")->fetchAll() as $p) {
        $out[(string)$p['model']] ??= ['input_price' => (float)$p['input_price'],
            'output_price' => (float)$p['output_price'], 'cached_price' => (float)$p['cached_price']];
    }
    return $out;
}

/** 源级专属价条数：[model_name => 条数]（同一模型可能多源各配一套） */
function model_catalog_source_price_counts(): array
{
    $out = [];
    foreach (db()->query('SELECT model, COUNT(*) AS c FROM price_rules
        WHERE source_id IS NOT NULL AND enabled = 1 GROUP BY model')->fetchAll() as $p) {
        $out[(string)$p['model']] = (int)$p['c'];
    }
    return $out;
}

/** 近 30 天各模型请求数：[model_name => 次数] */
function model_catalog_request_counts(): array
{
    $out = [];
    foreach (db()->query('SELECT model, COUNT(*) AS c FROM request_logs
        WHERE created_at >= DATE_SUB(NOW(), INTERVAL 30 DAY) GROUP BY model')->fetchAll() as $r) {
        $out[(string)$r['model']] = (int)$r['c'];
    }
    return $out;
}

/** 反代倍率聚合：[model_name => [最小非空倍率, 提供该倍率的渠道数]]（无值=null/0） */
function model_catalog_multipliers(): array
{
    $out = [];
    foreach (db()->query('SELECT model_id, MIN(multiplier) AS mn, COUNT(DISTINCT source_id) AS c
        FROM model_meta WHERE multiplier IS NOT NULL GROUP BY model_id')->fetchAll() as $r) {
        $out[(string)$r['model_id']] = ['multiplier' => (float)$r['mn'], 'sources' => (int)$r['c']];
    }
    return $out;
}

/** 渠道归属：显式绑定只数 models 里写明的源；含 '*' 的透传源进 channels 但不占 channel_count */
function model_catalog_channels(array $sources, string $model): array
{
    $channels = []; $bound = 0; $enabled = 0;
    foreach ($sources as $s) {
        $explicit = in_array($model, $s['list'], true);
        if (!$explicit && !in_array('*', $s['list'], true)) {
            continue;
        }
        // protocol 供前端区分普通/反代渠道（反代协议见 common/relay.php）
        $channels[] = ['id' => (int)$s['id'], 'name' => (string)$s['name'], 'tier' => (int)$s['tier'],
            'enabled' => (int)$s['enabled'], 'protocol' => (string)($s['protocol'] ?? '')];
        if ($explicit) {
            $bound++;
            $enabled += (int)$s['enabled'] === 1 ? 1 : 0;
        }
    }
    return [$channels, $bound, $enabled];
}

/**
 * 目录统计：[model_name => channel_count/enabled_channel_count/channels/price/price_default/source_price_count/req30/multiplier/multiplier_sources]
 * price 为 null 且 source_price_count=0 才是真正的「未定价」（只会走全站默认价）。
 * multiplier 取所有渠道里最小的非空倍率（越低越便宜），multiplier_sources=提供该倍率的渠道数；
 * 无渠道提供时为 null / 0（不是 0 倍率）。
 */
function model_catalog_stats(): array
{
    $sources = [];
    foreach (db()->query('SELECT id, name, tier, status AS enabled, models, protocol FROM api_sources ORDER BY priority ASC, id ASC')->fetchAll() as $s) {
        $list = json_decode((string)$s['models'], true);
        $s['list'] = is_array($list) ? $list : [];
        $sources[] = $s;
    }
    $prices = model_catalog_global_prices();
    $default = model_catalog_default_price();
    $srcPrice = model_catalog_source_price_counts();
    $req30 = model_catalog_request_counts();
    $mults = model_catalog_multipliers();
    $out = [];
    foreach (model_catalog_all() as $name => $row) {
        [$channels, $bound, $enabled] = model_catalog_channels($sources, (string)$name);
        $out[$name] = [
            'channel_count'         => $bound,
            'enabled_channel_count' => $enabled,
            'channels'              => $channels,
            'price'                 => $prices[$name] ?? null,
            'price_default'         => $default,
            'source_price_count'    => $srcPrice[$name] ?? 0,
            'req30'                 => $req30[$name] ?? 0,
            'multiplier'            => $mults[$name]['multiplier'] ?? null,
            'multiplier_sources'    => $mults[$name]['sources'] ?? 0,
        ];
    }
    return $out;
}
