<?php
/**
 * 模块 A 的执行层：按 token 预算裁剪消息 / 超限告警 / 无法裁剪时明确拒绝
 *
 * 从 common/context-budget.php 拆出（该文件同时承载「预算模型」与「裁剪执行」会超 200 行）。
 * 这里只做「拿到预算之后怎么动手」，预算怎么算是 context-budget.php 的事。
 *
 * 关联：common/context-budget.php（调用方）、common/trae-trim.php（轮次裁剪算法）、
 *       common/context-trim-note.php（摘要登记，进 MSG-DIAG）、common/token-estimate.php。
 */
declare(strict_types=1);

require_once __DIR__ . '/quality-record.php';
require_once __DIR__ . '/token-estimate.php';
require_once __DIR__ . '/trae-trim.php';
require_once __DIR__ . '/context-trim-note.php';
require_once __DIR__ . '/anthropic-error.php'; // client_api_error()：不依赖调用方已加载

/**
 * 按 token 预算裁剪消息。
 *
 * 复用 trae_trim_messages() 的「轮次分组 + 从新到旧累加 + system 必留」算法，
 * 只把字符预算换算成与当前请求自洽的字符数（chars × budget / est），
 * 因此不需要第二套裁剪算法（设计 5.5「不新写算法」）。
 *
 * @return array|null 裁剪后的消息；null 表示无法安全裁剪（已记录/已拦截）
 */
function ctx_trim_to_budget(array $msgs, int $msgBudget, int $est, ?float $ratio, array $budget): ?array
{
    $totalChars = prompt_chars_total($msgs);
    $sysTokens = est_tokens_system($msgs, $ratio);
    // system 本身就超预算：裁剪无法在不改变模型行为的前提下完成 → 明确报错，不伪装成功（设计 5.7）
    if ($sysTokens > $msgBudget) {
        ctx_reject($est, $msgBudget, $sysTokens);
    }
    $allowedChars = $est > 0
        ? (int)floor($totalChars * max(0, $msgBudget) / $est)
        : 0;
    if ($allowedChars <= 0) {
        ctx_reject($est, $msgBudget, $sysTokens);
    }
    $out = trae_trim_messages($msgs, $allowedChars, '通用上下文');
    if (!is_array($out) || $out === []) {
        ctx_reject($est, $msgBudget, $sysTokens);
    }
    $after = est_tokens_messages($out, $ratio);
    context_trim_note(sprintf(
        'context 预算：估算 %d → %d token（预算 %d，模式 %d，窗口 %s）',
        $est, $after, $msgBudget, (int)$budget['mode'], $budget['window'] === null ? '未知' : (string)$budget['window']
    ));
    return $out;
}

/** 超预算告警（透明模式下唯一动作；只在超过 settings.context_guard_warn_tokens 时记一条） */
function ctx_warn_if_needed(int $estTokens, array $budget, int $mode): void
{
    $warnAt = quality_int('context_guard_warn_tokens', 1, 100000000);
    if ($estTokens < $warnAt) {
        return;
    }
    $note = sprintf(
        'context 告警：估算 %d token 已超阈值 %d（预算 %s，模式 %d，未裁剪）',
        $estTokens, $warnAt,
        $budget['tokens'] === null ? '未知' : (string)$budget['tokens'], $mode
    );
    context_trim_note($note);
    error_log($note);
}

/** 无法安全裁剪：明确 400，说明估算值/预算/建议，绝不发出去让上游静默截断（设计 5.7） */
function ctx_reject(int $est, int $budget, int $sysTokens): never
{
    $msg = sprintf(
        '请求上下文估算约 %d token，超出该模型可用输入预算 %d token（system 消息本身约 %d token，无法安全裁剪）。'
        . '请缩短对话历史、减少粘贴内容，或改用上下文窗口更大的模型。',
        $est, $budget, $sysTokens
    );
    quality_record(['response_state' => 'context_budget_exceeded']);
    client_api_error($msg, 400, 'context_budget_exceeded');
}

/** 源级「字符/token」校准系数（api_sources.token_chars_ratio，NULL=按字符构成估算） */
function ctx_chars_ratio(array $source): ?float
{
    $v = $source['token_chars_ratio'] ?? null;
    if ($v === null || $v === '') {
        return null;
    }
    $f = (float)$v;
    return ($f > 0.5 && $f < 20.0) ? $f : null;
}

/** 消息数组的消息字符总数（与 prompt_chars 同口径，但含 tool_calls，用作裁剪比例基准） */
function prompt_chars_total(array $msgs): int
{
    $n = 0;
    foreach ($msgs as $m) {
        if (is_array($m)) {
            $n += trae_msg_chars($m);
        }
    }
    return $n;
}