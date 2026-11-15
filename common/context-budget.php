<?php
/**
 * 模块 A：上下文质量管理（预算计算 + 三模式裁剪）
 *
 * 对应设计：docs/MODEL_QUALITY_GUARD_DESIGN.md 第 5 章。
 *
 * 背景（实测）：77% 请求 >128k token、27% >250k token、最高 516,803 token，
 * 而承载它的是 flash 级模型；除 Trae 外所有渠道零裁剪（context_budget_chars 只被
 * trae-trim.php 读），这是「前后不一致、像换了一个人」最可能的来源。
 *
 * 三种模式（默认透明，见设计 5.4）：
 *   0 透明 —— 只算预算、超限只记录告警，**不裁剪**；未知窗口一律走这条
 *   1 平衡 —— 预算内原样传递；超预算按「完整轮次」从旧到新裁剪
 *   2 保护 —— 先用更严格的模型级预算（窗口的 60%），其余同平衡
 *
 * 生效模式的三级降级：model_meta.context_mode → api_sources.context_mode →
 *   settings.context_guard_mode（与 thinking_mode 的两级降级同一套写法，见设计 13.2）。
 *
 * 不做的事（设计 5.6）：不自动摘要、不随机删消息、不裁 system、不拆散
 *   tool_calls 与其 tool 结果、裁剪后不记录就不发。
 *
 * 预算模型（5.2）：
 *   input_budget = context_window
 *                - max(模型 max_output_tokens, 客户端 max_tokens)（封顶 65536）
 *                - 5% 安全边际
 *   messages 预算 = input_budget - estimated(tools)
 *   （system 由裁剪算法自己计入 messages 预算，若再单独减一次就是重复扣减，故不减。）
 *
 * 性能（第 10 章）：全部 O(n) 内存运算，不查库（能力走 model-capability 的单次缓存）、
 *   不查 Redis、不调用远端 tokenizer；透明模式下连裁剪函数都不会进入。
 *
 * 关联：common/token-estimate.php（估算）、common/trae-trim.php（轮次裁剪算法，复用）、
 *       common/model-capability.php（窗口/输出上限/模式覆盖）、
 *       common/quality-record.php（裁剪结果落库）、v1/index.php（调用点）。
 */
declare(strict_types=1);

require_once __DIR__ . '/quality-config.php';
require_once __DIR__ . '/quality-record.php';
require_once __DIR__ . '/token-estimate.php';
require_once __DIR__ . '/model-capability.php';
require_once __DIR__ . '/context-trim.php'; // 裁剪执行 / 拒绝 / 告警（同模块拆文件，控制单文件行数）

/** 安全边际：窗口的 5%（设计 5.2） */
const CTX_SAFETY_MARGIN = 0.05;
/** 输出预留的硬上限：与 v1 现有的 max_tokens 三字段截断保持一致 */
const CTX_MAX_OUTPUT_CAP = 65536;
/** 保护模式的预算比例：窗口的 60%（设计 5.4） */
const CTX_PROTECT_RATIO = 0.6;

/**
 * 本次请求生效的上下文模式：模型级 → 源级 → 全局。
 *
 * @param array  $source 实际使用的源
 * @param string $model  源内模型名
 * @return int 0 透明 / 1 平衡 / 2 保护
 */
function ctx_mode_resolve(array $source, string $model): int
{
    $modelMode = model_capability((int)($source['id'] ?? 0), $model, 'context_mode');
    if ($modelMode !== null && in_array($modelMode, [0, 1, 2], true)) {
        return $modelMode;
    }
    $srcMode = isset($source['context_mode']) && $source['context_mode'] !== null && $source['context_mode'] !== ''
        ? (int)$source['context_mode'] : null;
    if ($srcMode !== null && in_array($srcMode, [0, 1, 2], true)) {
        return $srcMode;
    }
    $global = quality_int('context_guard_mode', 0, 2);
    return in_array($global, [0, 1, 2], true) ? $global : QUALITY_CTX_TRANSPARENT;
}

/**
 * 计算本次请求的 messages 预算（tokens）。
 *
 * @return array{tokens:?int,window:?int,reserve:int,mode:int}
 *         tokens=null 表示窗口未知（不可能安全裁剪，只能走透明模式）
 */
function ctx_budget(array $source, string $model, array $body, int $mode): array
{
    $sid = (int)($source['id'] ?? 0);
    // 模型级显式预算优先（运营已实测过该模型的预算时直接用它，不再推算）
    $explicit = model_capability($sid, $model, 'input_budget_tokens');
    $window = model_capability($sid, $model, 'context_window');
    $maxOut = model_capability($sid, $model, 'max_output_tokens') ?? 0;
    if ($explicit !== null && $explicit > 0) {
        return ['tokens' => $explicit, 'window' => $window, 'reserve' => $maxOut, 'mode' => $mode];
    }
    if ($window === null || $window <= 0) {
        return ['tokens' => null, 'window' => null, 'reserve' => 0, 'mode' => $mode];
    }
    // 输出预留：模型声明值与客户端请求值取较大者，并封顶（客户端可能索要 128k 输出）
    $clientWant = 0;
    foreach (['max_tokens', 'max_completion_tokens', 'max_output_tokens'] as $f) {
        if (isset($body[$f])) {
            $clientWant = max($clientWant, (int)$body[$f]);
        }
    }
    $reserve = min(CTX_MAX_OUTPUT_CAP, max($maxOut, $clientWant));
    $budget = $mode === QUALITY_CTX_PROTECT ? (int)floor($window * CTX_PROTECT_RATIO) : $window;
    $budget = (int)floor($budget - $reserve - $budget * CTX_SAFETY_MARGIN);
    return ['tokens' => max(0, $budget), 'window' => $window, 'reserve' => $reserve, 'mode' => $mode];
}

/**
 * 应用上下文预算（在 prepare_upstream_request 之后、发上游之前调用一次）。
 *
 * @param array  $upstreamBody 已按源映射的请求体
 * @param array  $source       实际使用的源
 * @param string $model        源内模型名
 * @return array 处理后的请求体（未裁剪时与入参逐键相同）
 */
function ctx_apply(array $upstreamBody, array $source, string $model): array
{
    $msgs = $upstreamBody['messages'] ?? null;
    if (!is_array($msgs) || $msgs === []) {
        return $upstreamBody;
    }
    $mode = ctx_mode_resolve($source, $model);
    $ratio = ctx_chars_ratio($source);
    $est = est_tokens_messages($msgs, $ratio);
    $toolsTokens = est_tokens_tools($upstreamBody['tools'] ?? null, $ratio);
    $budget = ctx_budget($source, $model, $upstreamBody, $mode);

    // 透明模式（默认）：只算、只记、只告警；请求照原样发出（设计 5.4）
    if ($mode === QUALITY_CTX_TRANSPARENT) {
        ctx_warn_if_needed($est + $toolsTokens, $budget, $mode);
        return $upstreamBody;
    }
    // 平衡/保护：窗口未知时绝不猜测，退回透明（设计 11「预算未知 → 透明模式」）
    if ($budget['tokens'] === null) {
        ctx_warn_if_needed($est + $toolsTokens, $budget, $mode);
        return $upstreamBody;
    }
    $msgBudget = max(0, $budget['tokens'] - $toolsTokens);
    if ($est <= $msgBudget) {
        return $upstreamBody; // 预算内：一个字节都不改（设计 14.3 首条用例）
    }
    $trimmed = ctx_trim_to_budget($msgs, $msgBudget, $est, $ratio, $budget);
    if ($trimmed === null) {
        return $upstreamBody; // 无法安全裁剪的极端情形已在内部拦住/告警
    }
    $upstreamBody['messages'] = $trimmed;
    // 只记「裁剪事实」；prompt_chars_sent 由调用方随后按 prompt_chars() 口径统一写，
    // 避免这里用含 tool_calls 的字符口径把同一个字段写成两套单位。
    quality_record([
        'trim_applied'            => 1,
        'trimmed_messages_count'  => max(0, count($msgs) - count($trimmed)),
    ]);
    return $upstreamBody;
}

