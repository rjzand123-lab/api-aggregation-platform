<?php
/**
 * 模块 D：模型参数与能力适配（分级记录 + 可选拒绝）
 *
 * 对应设计：docs/MODEL_QUALITY_GUARD_DESIGN.md 第 8 章。
 *
 * 现状：网关对参数的策略是「按上游能力 unset」，但没有分级、没有记录，
 * 事后无法回答「这次请求到底被改了哪些参数」。本模块补齐分级与档案：
 *   P0 透传 / P1 安全转换 / P2 安全忽略 / P3 必须拒绝 / P4 需实测（能力未知，按 P0 透传）。
 *
 * 默认行为（settings.param_guard=0）：**保留现有策略**，只把分级结果写成档案串
 *   落到 request_logs.parameter_profile，例如 `think:1,maxtok:65536,tools:keep`。
 * 开关置 1：分级策略生效——命中 P3（不支持且忽略会改变任务意图）时 400 拒绝并说明原因，
 *   而不是静默删掉参数（设计 8.1）。
 *
 * 能力未知的模型：三态列 NULL 一律按 P4 透传，绝不自行推断（设计 8.4）。
 *
 * 关联：v1/request-prep.php（调用方）、common/model-meta.php（能力列读取）、
 *       common/thinking-mode.php（thinking 策略）、common/quality-record.php（落库）。
 */
declare(strict_types=1);

require_once __DIR__ . '/quality-config.php';
require_once __DIR__ . '/quality-record.php';
require_once __DIR__ . '/model-capability.php'; // model_capability()：P3 判定的唯一依据

/** 参数等级常量（与设计 8.1 对应） */
const PARAM_P0_PASSTHROUGH = 'P0';
const PARAM_P1_CONVERT = 'P1';
const PARAM_P2_IGNORE = 'P2';
const PARAM_P3_REJECT = 'P3';
const PARAM_P4_UNKNOWN = 'P4';

/**
 * 生成参数档案摘要并记录（P2 阶段的全部动作）。
 *
 * 档案格式固定为 `k:v` 逗号分隔，便于后台按字符串搜索：
 *   think   1=请求发往上游带了 thinking / 0=没有
 *   thinkmode 模型+源共同决定的模式（0 自动 / 1 总是 / 2 从不）
 *   maxtok  实际生效的最大输出 token（三种字段名归一后的值）
 *   tools   keep=保留 / drop=被摘掉 / none=本来没有
 *   effort  reasoning_effort 现值（无则省略）
 *   rf      response_format 的 type（无则省略）
 *   tc      tool_choice 是否透传
 *
 * @param array $upstreamBody 实际发往上游的请求体
 * @param int   $thinkMode    thinking 模式（0/1/2）
 */
function param_profile_record(array $upstreamBody, int $thinkMode): void
{
    if (!quality_log_enabled()) {
        return;
    }
    $parts = [];
    $parts[] = 'think:' . (isset($upstreamBody['thinking']) ? 1 : 0);
    $parts[] = 'thinkmode:' . $thinkMode;
    // 最大输出：三种字段名同时存在时以 max_tokens 为准（网关截断的是各自字段，这里只做展示）
    $maxTok = 0;
    foreach (['max_tokens', 'max_completion_tokens', 'max_output_tokens'] as $f) {
        if (isset($upstreamBody[$f])) {
            $maxTok = max($maxTok, (int)$upstreamBody[$f]);
        }
    }
    if ($maxTok > 0) {
        $parts[] = 'maxtok:' . $maxTok;
    }
    if (isset($upstreamBody['tools']) && is_array($upstreamBody['tools'])) {
        $parts[] = 'tools:keep' . (count($upstreamBody['tools']) > 0 ? '' : '0');
    } else {
        $parts[] = 'tools:none';
    }
    if (isset($upstreamBody['reasoning_effort']) && is_scalar($upstreamBody['reasoning_effort'])) {
        $parts[] = 'effort:' . mb_substr((string)$upstreamBody['reasoning_effort'], 0, 16, 'UTF-8');
    }
    if (isset($upstreamBody['response_format']['type'])) {
        $parts[] = 'rf:' . mb_substr((string)$upstreamBody['response_format']['type'], 0, 16, 'UTF-8');
    }
    if (isset($upstreamBody['tool_choice'])) {
        $parts[] = 'tc:1';
    }
    quality_record(['parameter_profile' => mb_substr(implode(',', $parts), 0, 191, 'UTF-8')]);
}

/**
 * P3 拒绝判定：只在 param_guard=1 且模型能力**明确为不支持**时才拒绝。
 *
 * 当前纳入 P3 的参数只有一类：客户端显式要求工具调用（tools 非空）而该模型
 * `model_meta.supports_tools = 0`。理由：静默摘掉 tools 会让模型改用纯文本回答，
 * 直接改变任务形态（客户端的 agent 循环会空转），属于「忽略会改变任务意图」。
 * 能力为 NULL（未知）按 P4 透传，不在此拒绝（设计 8.4 三态）。
 *
 * @param array  $body        客户端原始请求体（归一后、未按源适配）
 * @param array  $source      实际使用的源
 * @param string $model       模型名（源内写法）
 * @return string 拒绝原因；空串=不拒绝
 */
function param_guard_reject_reason(array $body, array $source, string $model): string
{
    if (!quality_flag('param_guard')) {
        return '';
    }
    if (empty($body['tools']) || !is_array($body['tools'])) {
        return '';
    }
    $supports = model_capability((int)($source['id'] ?? 0), $model, 'supports_tools');
    if ($supports !== 0) {
        return ''; // 1=支持 或 NULL=未知（按 P4 透传），都不拒绝
    }
    return '模型 "' . $model . '" 不支持工具调用（tools），无法完成本次任务；'
        . '请移除 tools 后重发，或改用支持工具调用的模型';
}