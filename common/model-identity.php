<?php
/**
 * 模型身份归一（大小写不敏感合并）
 *
 * 背景：model_catalog.model_name 的唯一索引是 utf8mb4_unicode_ci（大小写不敏感），
 * 所以 "DeepSeek-V4-Flash"（Trae 上游内部 ID）与 "deepseek-v4-flash"（日日新）
 * 在目录里本来就是同一行；但代码里多处按 PHP 字符串精确比较（source_supports、
 * 渠道统计、列表去重、abilities 索引），导致同一个模型在「渠道/路由/列表」里
 * 各算各的——用户看到的就是「同模型没有合并」。
 *
 * 解决思路：保存源时把模型名归一到目录里已存在的写法（仅大小写差异），
 * 并把源里的原始写法写进 api_sources.model_map；转发时 source_map_model()
 * 再用它还原成上游要求的精确大小写（Trae 必须收到 DeepSeek-V4-Flash）。
 *
 * 关联：common/model-catalog.php（目录）、v1/request-prep.php（model_map 消费方）、
 *       api/{admin,user}-routes/source-manage.php（保存入口）、
 *       common/migrate-model-identity.php（存量数据一次性归一）。
 */
declare(strict_types=1);

require_once __DIR__ . '/model-catalog.php';

/**
 * 目录内「大小写不敏感」查找。
 * @param array<string,mixed>|null $catalog 传入已加载目录可省一次查询
 * @return string|null 命中返回目录里的规范写法；未命中 null
 */
function model_identity_canonical(string $name, ?array $catalog = null): ?string
{
    $name = trim($name);
    if ($name === '') {
        return null;
    }
    $catalog ??= model_catalog_all();
    if (isset($catalog[$name])) {
        return $name;
    }
    $lower = mb_strtolower($name, 'UTF-8');
    foreach ($catalog as $canonical => $_) {
        if (mb_strtolower((string)$canonical, 'UTF-8') === $lower) {
            return (string)$canonical;
        }
    }
    return null;
}

/**
 * 归一一个源的模型集合（模型/多模态/model_map/model_meta 同步换名）。
 *
 * 规则：
 *   - 目录里有同模型（仅大小写不同）→ 用目录写法，原写法写入 model_map
 *   - 模型映射里已有的键不覆盖（用户手工映射优先）
 *   - 目录里没有 → 保持原样（首次出现的写法会成为目录写法）
 *
 * @param string[]               $models 模型列表
 * @param array<string,string>   $map    现有 model_map
 * @param string[]               $vision 多模态模型
 * @param array<string,mixed>    $meta   前端提交的 model_meta（键=模型名）
 * @return array{0:string[],1:array<string,string>,2:string[],3:array<string,mixed>}
 */
function model_identity_apply(array $models, array $map, array $vision, array $meta = []): array
{
    $catalog = model_catalog_all();
    $outMap = $map;
    $convert = static function (string $name) use ($catalog, &$outMap): string {
        $name = trim($name);
        if ($name === '') {
            return '';
        }
        $canonical = model_identity_canonical($name, $catalog);
        if ($canonical === null || $canonical === $name) {
            return $name;
        }
        // 仅大小写差异才合并；原写法保留给转发层（source_map_model）
        if (!isset($outMap[$canonical]) || trim((string)$outMap[$canonical]) === '') {
            $outMap[$canonical] = $name;
        }
        return $canonical;
    };

    $outModels = [];
    foreach ($models as $m) {
        if (!is_string($m)) {
            continue;
        }
        $m = $convert($m);
        if ($m !== '') {
            $outModels[$m] = true;
        }
    }
    $outVision = [];
    foreach ($vision as $m) {
        if (!is_string($m)) {
            continue;
        }
        $m = $convert($m);
        if ($m !== '') {
            $outVision[$m] = true;
        }
    }
    $outMeta = [];
    foreach ($meta as $k => $v) {
        $m = $convert((string)$k);
        if ($m !== '') {
            $outMeta[$m] = $v;
        }
    }
    return [array_keys($outModels), $outMap, array_keys($outVision), $outMeta];
}

/**
 * 把 JSON 字符串形态的 field 走一遍归一，返回可直接写库的 JSON。
 * @param array<string,string> $map
 * @return array{0:string,1:string,2:string} [modelsJson, visionJson, mapJson]
 */
function model_identity_json(string $modelsJson, string $visionJson, string $mapJson): array
{
    $models = json_decode($modelsJson, true);
    $vision = json_decode($visionJson, true);
    $map = json_decode($mapJson, true);
    $models = is_array($models) ? array_values(array_filter($models, 'is_string')) : [];
    $vision = is_array($vision) ? array_values(array_filter($vision, 'is_string')) : [];
    $map = is_array($map) ? $map : [];
    if (!$models && !$vision) {
        return [$modelsJson, $visionJson, $mapJson];
    }
    [$nm, $nmap, $nvis] = model_identity_apply($models, $map, $vision);
    if ($nm === $models && $nvis === $vision && $nmap === $map) {
        return [$modelsJson, $visionJson, $mapJson];
    }
    $enc = static fn($v): string => (string)json_encode($v, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES);
    return [$enc($nm), $enc($nvis), $enc($nmap)];
}
