<?php
/**
 * 模型质量保障：开关读取（settings 表）
 *
 * 对应设计：docs/MODEL_QUALITY_GUARD_DESIGN.md 第 13 章「配置项设计」。
 * 六个模块开关的语义（0 = 现有行为，1 = 新行为）：
 *   context_guard_mode       0 透明 / 1 平衡 / 2 保护（模块 A；源/模型可覆盖）
 *   context_guard_warn_tokens 超此估算 token 数即记录告警（透明模式下唯一动作）
 *   model_identity_guard     0 记录 only / 1 记录 + 阻断非法换模型（模块 B）
 *   protocol_validate        0 记录 / 1 记录 + 拦截非法 tool 配对（模块 C）
 *   param_guard              0 现有策略 / 1 分级策略（P3 拒绝）（模块 D）
 *   response_integrity       0 不落状态 / 1 五类状态落库（模块 E）
 *   quality_log_fields       0 不写诊断列 / 1 写（默认 1，纯增列）
 *
 * 性能红线：所有开关在单次请求内只读一次（静态缓存），不产生重复查询。
 * 关联：common/quality-record.php（收集器）、common/proxy-logger.php（落库）、
 *       api/admin-routes/settings.php（后台读写）。
 */
declare(strict_types=1);

require_once __DIR__ . '/settings.php';

/** 上下文模式常量（0 透明 / 1 平衡 / 2 保护），供各模块共用 */
const QUALITY_CTX_TRANSPARENT = 0;
const QUALITY_CTX_BALANCE = 1;
const QUALITY_CTX_PROTECT = 2;

/** 开关默认值：与设计文档 13.1 一致（全部默认「不改变现有行为」） */
function quality_defaults(): array
{
    return [
        'context_guard_mode'        => '0',
        'context_guard_warn_tokens' => '200000',
        'model_identity_guard'      => '0',
        'protocol_validate'         => '0',
        'param_guard'               => '0',
        'response_integrity'        => '0',
        'quality_log_fields'        => '1',
    ];
}

/**
 * 读取单个开关（静态缓存，单次请求只查一次库）。
 * 库未就绪/键不存在时返回设计默认值，绝不让开关失效于异常。
 */
function quality_switch(string $key): string
{
    static $cache = [];
    if (array_key_exists($key, $cache)) {
        return $cache[$key];
    }
    $defaults = quality_defaults();
    $def = $defaults[$key] ?? '0';
    try {
        $cache[$key] = setting_get($key, $def);
    } catch (Throwable $e) {
        $cache[$key] = $def;
    }
    return $cache[$key];
}

/** 开关是否等于预期值（默认按 '1' 判断） */
function quality_flag(string $key, string $expect = '1'): bool
{
    return quality_switch($key) === $expect;
}

/** 读取整数型开关（越界/非数字回落默认值） */
function quality_int(string $key, int $min = 0, int $max = 100000000): int
{
    $v = (int)quality_switch($key);
    return ($v < $min || $v > $max) ? (int)(quality_defaults()[$key] ?? 0) : $v;
}

/** 是否写诊断列（quality_log_fields，默认 1） */
function quality_log_enabled(): bool
{
    return quality_flag('quality_log_fields');
}

/**
 * 是否有任何「会读模型能力/做结构校验」的开关被打开。
 * 用于跳过未启用模块的开销（P1 只落诊断列时不需要读 model_meta 能力）。
 */
function quality_any_guard(): bool
{
    return quality_switch('context_guard_mode') !== '0'
        || quality_flag('param_guard')
        || quality_flag('protocol_validate');
}