<?php
/**
 * 后台「模型管理」路由：模型目录列表 / 保存 / 显隐切换
 * 数据层（目录、渠道统计、价格、近 30 天请求数）来自 common/model-catalog.php，
 * 本文件只做入参校验、筛选排序与响应组装；写操作一律 CSRF + 参数化。
 */
declare(strict_types=1);

require_once __DIR__ . '/../../common/model-catalog.php';
require_once __DIR__ . '/../../common/model-catalog-stats.php';
require_once __DIR__ . '/../../common/abilities.php';

/** 解析 0/1 状态入参：仅接受 0/1（含字符串 "0"/"1"），其余返回 null */
function model_status_value(mixed $v): ?int
{
    if ($v === 0 || $v === '0') { return 0; }
    if ($v === 1 || $v === '1') { return 1; }
    return null;
}

/** 校验模型名入参（POST）：必须是字符串、非空、≤191 字符；失败即 api_err */
function model_name_input(array $b): string
{
    $name = isset($b['model_name']) && is_string($b['model_name']) ? trim($b['model_name']) : '';
    if ($name === '') {
        api_err('模型名不能为空');
    }
    if (mb_strlen($name, 'UTF-8') > 191) {
        api_err('模型名过长（最多 191 个字符）');
    }
    return $name;
}

/** tags 归一：接受逗号分隔字符串（数组也兼容），trim/去空后统一用英文逗号 */
function model_tags_input(mixed $v): string
{
    if (is_array($v)) {
        // 逐项转字符串，禁止把数组整体 (string) 强转（会变成 "Array" 入库）
        $v = implode(',', array_map(static fn($t): string => is_scalar($t) ? trim((string)$t) : '', $v));
    } elseif (!is_scalar($v)) {
        api_err('标签格式不正确');
    }
    $parts = preg_split('/[,，]/u', (string)$v) ?: [];
    $tags = implode(',', array_filter(array_map('trim', $parts), static fn(string $t): bool => $t !== ''));
    if (mb_strlen($tags, 'UTF-8') > 255) {
        api_err('标签过长（最多 255 个字符）');
    }
    return $tags;
}

/** 读取 GET 字符串参数：非标量（如 q[]=x）按缺省值处理，避免 Array 告警 */
function model_query_str(string $key, string $default = ''): string
{
    $v = $_GET[$key] ?? null;
    return is_scalar($v) ? (string)$v : $default;
}

// ---------- 模型列表（只读） ----------
if ($route === 'models') {
    $q = trim(model_query_str('q'));
    if ($q !== '' && mb_strlen($q, 'UTF-8') > 100) { $q = mb_substr($q, 0, 100, 'UTF-8'); }
    $status = model_query_str('status', 'all');
    if (!in_array($status, ['all', '1', '0'], true)) { $status = 'all'; }
    // 空串/all = 全部；never_used 为 unused 的兼容别名；未识别值一律按不过滤处理
    $hint = model_query_str('hint', 'all');
    if ($hint === 'never_used') { $hint = 'unused'; }
    if (!in_array($hint, ['', 'all', 'no_channel', 'no_price', 'unused'], true)) { $hint = 'all'; }
    $page = max(1, (int)($_GET['page'] ?? 1));
    $size = (int)($_GET['size'] ?? 50);
    if ($size < 1) { $size = 50; }
    if ($size > 200) { $size = 200; }

    $all = model_catalog_all();
    $stats = model_catalog_stats();
    $summary = ['total' => count($all), 'visible' => 0, 'hidden' => 0, 'no_channel' => 0, 'no_price' => 0];
    $items = [];
    foreach ($all as $name => $row) {
        $name = (string)$name;
        $st = $stats[$name] ?? ['channel_count' => 0, 'enabled_channel_count' => 0, 'channels' => [], 'price' => null, 'req30' => 0];
        if ((int)($row['status'] ?? 0) === 1) { $summary['visible']++; } else { $summary['hidden']++; }
        if ((int)$st['channel_count'] === 0) { $summary['no_channel']++; }
        // 「无专属价」= 既没有全站精确模型价，也没有任何源级专属价（只会落到全站默认价）
        if ($st['price'] === null && (int)($st['source_price_count'] ?? 0) === 0) { $summary['no_price']++; }
        // 模型名模糊匹配：按字面子串比较（等价 SQL LIKE '%q%'，% 与 _ 不作通配符）
        if ($q !== '' && mb_stripos($name, $q, 0, 'UTF-8') === false) { continue; }
        if ($status !== 'all' && (int)$row['status'] !== (int)$status) { continue; }
        if ($hint === 'no_channel' && (int)$st['channel_count'] !== 0) { continue; }
        if ($hint === 'no_price' && !($st['price'] === null && (int)($st['source_price_count'] ?? 0) === 0)) { continue; }
        if ($hint === 'unused' && (int)$st['req30'] !== 0) { continue; }
        $items[] = [
            'model_name'            => $name,
            'vendor'                => (string)($row['vendor'] ?? ''),
            'upstream_name'         => (string)($row['upstream_name'] ?? ''),
            'status'                => (int)($row['status'] ?? 0),
            'is_free'               => (int)($row['is_free'] ?? 0),
            'coding_ref'            => (int)($row['coding_ref'] ?? 0),
            'tags'                  => (string)($row['tags'] ?? ''),
            'channel_count'         => (int)$st['channel_count'],
            'enabled_channel_count' => (int)$st['enabled_channel_count'],
            'channels'              => $st['channels'],
            'price'                 => $st['price'],
            'price_default'         => $st['price_default'] ?? null,
            'source_price_count'    => (int)($st['source_price_count'] ?? 0),
            'req30'                 => (int)$st['req30'],
        ];
    }

    // 排序：可见优先 → 渠道多优先 → 模型名升序
    usort($items, static function (array $a, array $b): int {
        if ($a['status'] !== $b['status']) {
            return $b['status'] <=> $a['status'];
        }
        if ($a['channel_count'] !== $b['channel_count']) {
            return $b['channel_count'] <=> $a['channel_count'];
        }
        return strcmp($a['model_name'], $b['model_name']);
    });
    api_ok([
        'items'   => array_slice($items, ($page - 1) * $size, $size),
        'total'   => count($items),
        'page'    => $page,
        'size'    => $size,
        'summary' => $summary,
    ]);
}

// ---------- 保存模型（仅更新已存在的目录项） ----------
if ($route === 'model_save') {
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $b = api_body();
    $name = model_name_input($b);
    $catalog = model_catalog_all();
    if (!isset($catalog[$name])) { api_err('模型不存在，无法保存'); }
    $row = ['model_name' => $name];
    if (array_key_exists('status', $b)) {
        $status = model_status_value($b['status']);
        if ($status === null) { api_err('状态只能是 0 或 1'); }
        $row['status'] = $status;
    }
    if (array_key_exists('tags', $b)) { $row['tags'] = model_tags_input($b['tags']); }
    if (array_key_exists('upstream_name', $b)) {
        if (!is_scalar($b['upstream_name'])) { api_err('上游模型名格式不正确'); }
        $row['upstream_name'] = trim((string)$b['upstream_name']);
        if (mb_strlen($row['upstream_name'], 'UTF-8') > 191) { api_err('上游模型名过长（最多 191 个字符）'); }
    }
    if (array_key_exists('sort', $b)) {
        $sort = $b['sort'];
        if (!is_int($sort) && !(is_string($sort) && preg_match('/^-?\d+$/', $sort) === 1)) { api_err('排序值必须为整数'); }
        $sort = (int)$sort;
        if ($sort < -2147483648 || $sort > 2147483647) { api_err('排序值超出范围'); }
        $row['sort'] = $sort;
    }
    model_catalog_upsert($row);
    // 模型元数据变化：清路由索引缓存（当前 enabled 只按源启用计算，无需重建全部行）
    try {
        abilities_clear_cache();
    } catch (\Throwable $e) {
        error_log('model_save abilities_clear_cache 失败：' . $e->getMessage());
    }
    api_ok(['message' => '已保存']);
}

// ---------- 显隐切换 ----------
if ($route === 'model_toggle') {
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $b = api_body();
    $name = model_name_input($b);
    $status = model_status_value($b['status'] ?? null);
    if ($status === null) { api_err('状态只能是 0 或 1'); }
    $catalog = model_catalog_all();
    if (!isset($catalog[$name])) { api_err('模型不存在'); }
    model_catalog_set_status($name, $status);
    // 模型显隐变化后重建索引（为后续「隐藏模型不参与路由」步骤保持一致；失败只记日志不回滚）
    try {
        abilities_rebuild();
    } catch (\Throwable $e) {
        error_log('model_toggle abilities_rebuild 失败：' . $e->getMessage());
    }
    api_ok(['message' => $status === 1 ? '已启用' : '已隐藏']);
}
