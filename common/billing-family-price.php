<?php
/**
 * 模型家族参考价（自动定价用）
 *
 * 目的：新增一个「没见过的模型」时不必手工去费率页配价——按模型名匹配家族模式，
 * 自动套用该家族的参考单价。这与项目既有惯例一致：
 *   price_rules_bak_20260909 里 glm-4.7-flash（免费模型）标注「参考 glm-4-plus 定价」、
 *   llama-3.3-70b（免费模型）标注「参考 Llama 3 70B 定价」——
 *   免费档同样是按参考价计费，而不是 0。
 *
 * 匹配方式：**正则列表按顺序**逐个尝试，先命中者生效，因此顺序即优先级：
 *   越具体的写在越前面（glm.*flashx → glm.*flash → glm-5 → glm）。
 *   全部未命中返回 null，由调用方回落到「全站+通配」规则。
 *
 * 单价顺序：[输入, 输出, 缓存命中]，单位元/千 token（= 元每百万 / 1000）。
 * 改价只改这里，再重跑 scripts/billing-autoprice.php 把结果落到 price_rules。
 *
 * 关联：common/billing-helpers.php（billing_price 命中通配规则时用本表兜底）
 */
declare(strict_types=1);

/**
 * 家族模式表：[正则, [输入, 输出, 缓存命中], 说明]
 * 正则对小写、已去组织前缀的模型名匹配。
 */
function billing_family_patterns(): array
{
    return [
        // ── DeepSeek（官方价，与 price_rules 的精确规则一致；这里只作兜底）──
        ['/deepseek.*pro/', [0.009, 0.027, 0.0003], 'DeepSeek Pro 官方价'],
        ['/deepseek/',      [0.002, 0.008, 0.00004], 'DeepSeek Flash 官方价（高峰）'],
        // ── 智谱 GLM（官方价）──
        ['/glm.*flashx/',   [0.002, 0.007, 0.00057], 'GLM-5.3-FlashX 官方价'],
        ['/glm.*flash/',    [0.0008, 0.0028, 0.00023], 'GLM-5.3-Flash 官方价'],
        ['/glm-?5/',        [0.008, 0.028, 0.002], 'GLM-5.x 官方价'],
        ['/glm/',           [0.001, 0.002, 0.0005], 'GLM-4.x 参考价'],
        // ── 小米 MiMo（官方价）──
        ['/mimo.*ultraspeed/', [0.03, 0.06, 0.00025], 'MiMo V2.6 Pro UltraSpeed 官方价'],
        ['/mimo.*pro/',     [0.003, 0.006, 0.000025], 'MiMo V2.6 Pro 官方价'],
        ['/mimo/',          [0.001, 0.002, 0.00002], 'MiMo V2.6 Flash 官方价'],
        // ── 上游免费档：按历史惯例取参考价（非 0）──
        ['/agnes/',         [0.001, 0.002, 0.0001], 'Agnes 免费档参考价'],
        ['/sensenova/',     [0.001, 0.002, 0.0001], '日日新免费档参考价'],
        ['/^hy\d/',         [0.001, 0.002, 0.0001], 'WorkBuddy 反代参考价'],
        ['/gemini/',        [0.001, 0.002, 0.0001], 'Gemini 免费档参考价'],
        // ── 其它常见家族：先给统一参考价，用出真实账单后再精修 ──
        ['/kimi|moonshot/', [0.001, 0.002, 0.0001], 'Kimi 参考价'],
        ['/qwen/',          [0.001, 0.002, 0.0001], 'Qwen 参考价'],
        ['/doubao/',        [0.001, 0.002, 0.0001], '豆包参考价'],
        ['/claude/',        [0.001, 0.002, 0.0001], 'Claude 参考价'],
        ['/gpt|^o\d/',      [0.001, 0.002, 0.0001], 'GPT 参考价'],
        ['/glm|llama|mistral|gemma|codestral/', [0.001, 0.002, 0.0005], '开源模型参考价'],
    ];
}

/**
 * 按模型名查家族参考价。
 * @param string $model 原始或已归一的模型名（内部再归一：去组织前缀、小写、分隔符统一）
 * @return array{0:float,1:float,2:float}|null [输入, 输出, 缓存命中]，未命中返回 null
 */
function billing_family_price(string $model): ?array
{
    $name = strtolower(trim($model));
    if ($name === '') {
        return null;
    }
    // 去组织前缀：deepseek-ai/DeepSeek-V4.1-Flash-1017 → deepseek-v4.1-flash-1017
    $slash = strrpos($name, '/');
    if ($slash !== false && $slash < strlen($name) - 1) {
        $name = substr($name, $slash + 1);
    }
    $name = str_replace(['_', ' '], '-', $name);

    foreach (billing_family_patterns() as [$re, $price, $note]) {
        if (preg_match($re, $name)) {
            return $price;
        }
    }
    return null;
}

/** 家族命中时的可读说明（写进自动生成规则的 remark，便于溯源） */
function billing_family_note(string $model): string
{
    $name = strtolower(trim($model));
    $slash = strrpos($name, '/');
    if ($slash !== false && $slash < strlen($name) - 1) {
        $name = substr($name, $slash + 1);
    }
    $name = str_replace(['_', ' '], '-', $name);
    foreach (billing_family_patterns() as [$re, $price, $note]) {
        if (preg_match($re, $name)) {
            return $note;
        }
    }
    return '';
}
