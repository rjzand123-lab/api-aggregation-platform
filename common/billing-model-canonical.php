<?php
/**
 * 计费用模型名归一：把「同一个模型的多种写法」收敛成一个规范名。
 *
 * 为什么需要：计费用的是**上游返回的模型名**（v1/response-handler.php 传 $usedModel），
 * 而不同源对同一模型用了不同写法，导致完全相同的模型被按不同规则计价：
 *
 *   deepseek-flash                       （日日新 9）
 *   deepseek-v4-flash                    （Trae 66，官方旧名）
 *   DeepSeek-V4.1-Flash                  （AMD 72）
 *   deepseek-ai/DeepSeek-V4.1-Flash-1017 （魔塔 73）
 *
 * DeepSeek 官方文档明确：`deepseek-flash` 即 DeepSeek-V4.1-Flash-1017；
 * 旧名 `deepseek-v4-flash`、`deepseek-v4-flash-vision-exp` 仍可调用，
 * 但请求由 V4.1-Flash-1017 提供服务并按 Flash 价格计费。
 * 因此这些写法必须归一到同一计费键，否则「一条规则覆盖全部 Flash」做不到。
 *
 * 归一策略（保守、显式）：
 *   1) 去掉组织前缀（取最后一个 `/` 之后），大小写不敏感比较；
 *   2) 命中 DeepSeek Flash 家族 → 'deepseek-flash'
 *   3) 命中 DeepSeek Pro   家族 → 'deepseek-v4-pro'
 *   4) 其它模型**原样返回**，绝不猜测——避免把 agnes/glm/mimo 等含 flash 的
 *      别家模型误并入 DeepSeek 价。
 *
 * 关联：common/billing-helpers.php（billing_price 先归一再查规则）
 */
declare(strict_types=1);

/** DeepSeek Flash 家族：deepseek-flash / deepseek-v4-flash / v4.1-flash(-1017/-event/-sg…) */
const BILLING_CANON_FLASH = 'deepseek-flash';

/** DeepSeek Pro 家族：deepseek-v4-pro(-0813…) */
const BILLING_CANON_PRO = 'deepseek-v4-pro';

/**
 * 计费键归一。非 DeepSeek 家族原样返回。
 */
function billing_model_canonical(string $model): string
{
    $raw = trim($model);
    if ($raw === '') {
        return $raw;
    }
    // 去组织前缀：deepseek-ai/DeepSeek-V4.1-Flash-1017 → DeepSeek-V4.1-Flash-1017
    $name = $raw;
    $slash = strrpos($name, '/');
    if ($slash !== false && $slash < strlen($name) - 1) {
        $name = substr($name, $slash + 1);
    }
    $n = strtolower($name);
    // 把分隔符统一成 '-'，兼容 deepseek_v4.1_flash / deepseek v4 flash 这类写法
    $n = str_replace(['_', ' '], '-', $n);

    // Flash：deepseek-flash / deepseek-v4-flash / deepseek-v4.1-flash
    //        以及带后缀的 -1017 / -1017-event / -sg / -vision-exp
    // 注意：pro 不能命中本式（表达式中是 flash 字面量）。
    if (preg_match('/^deepseek-(?:v4(?:\.\d+)?-)?flash(?:-[a-z0-9][a-z0-9.\-]*)?$/', $n)) {
        return BILLING_CANON_FLASH;
    }
    if (preg_match('/^deepseek-(?:v4(?:\.\d+)?-)?pro(?:-[a-z0-9][a-z0-9.\-]*)?$/', $n)) {
        return BILLING_CANON_PRO;
    }
    return $raw;
}

/** 该模型是否归属 DeepSeek 计费家族（归一后不等于原名即为是） */
function billing_model_is_deepseek(string $model): bool
{
    return billing_model_canonical($model) !== trim($model);
}
