<?php
/**
 * Token 估算（L1：字符构成系数法）——模块 A 的预算判定基础
 *
 * 对应设计：docs/MODEL_QUALITY_GUARD_DESIGN.md 5.3 节「禁止在请求路径上调用远端 tokenizer」。
 *
 * 为什么不引 tokenizer：请求路径上跑远端/本地 BPE 分词器，30 万字符量级要几十到几百毫秒，
 * 与本项目「管理开销 < 5ms」的红线冲突，且各上游 tokenizer 不同、也没法统一。
 *
 * L1 算法（O(n) 且只用 C 层函数，不做逐字符 PHP 循环）：
 *   CJK 字符约 1 token/字，ASCII 约 4 字符/token。
 *   利用 UTF-8 长度差反推 CJK 字数：cjk ≈ (strlen - mb_strlen) / 2
 *   （一个 CJK 字符占 3 字节但算 1 个字符，比 ASCII 多 2 字节；ASCII 与 2 字节拉丁文会略微高估，
 *   属可接受的保守方向——宁可高估预算占用，也不要低估后把请求撑爆上游）。
 *   有源级校准系数 api_sources.token_chars_ratio（字符/token）时优先用它，
 *   该值由历史 request_logs.prompt_chars / prompt_tokens 回归得出（设计 5.3 L2）。
 *
 * 关联：common/context-budget.php（唯一消费方，预算计算与裁剪）。
 */
declare(strict_types=1);

require_once __DIR__ . '/trae-trim.php'; // trae_msg_chars(): 单条消息的字符口径（含 tool_calls）

/** 每条消息的固定结构开销（role/分隔符等），与主流 chat 模板的经验值一致 */
const TOKEN_MSG_OVERHEAD = 4;

/**
 * 估算一段文本的 token 数。
 *
 * @param string   $text  文本
 * @param float|null $ratio 校准系数：字符/token（>0 时直接除，跳过字符构成估算）
 */
function est_tokens_text(string $text, ?float $ratio = null): int
{
    if ($text === '') {
        return 0;
    }
    if ($ratio !== null && $ratio > 0) {
        return (int)ceil(mb_strlen($text, 'UTF-8') / $ratio);
    }
    $chars = mb_strlen($text, 'UTF-8');
    if ($chars === 0) {
        return 0;
    }
    $bytes = strlen($text);
    // UTF-8 多字节额外字节数的一半 ≈ CJK 字符数（见文件头）
    $cjk = (int)max(0, min($chars, ($bytes - $chars) / 2));
    return (int)ceil($cjk * 1.0 + ($chars - $cjk) * 0.25);
}

/**
 * 估算一条消息的 token 数（content + tool_calls + 结构开销）。
 * 字符口径直接复用 trae_msg_chars()，避免同一件事两套算法。
 */
function est_tokens_message(mixed $m, ?float $ratio = null): int
{
    if (!is_array($m)) {
        return 0;
    }
    $chars = trae_msg_chars($m);
    if ($chars <= 0) {
        return TOKEN_MSG_OVERHEAD;
    }
    // 按该消息自身的字符构成估算，而不是把整段当纯文本（tool_calls 的 JSON 是 ASCII 为主）
    $text = '';
    $c = $m['content'] ?? null;
    if (is_string($c)) {
        $text = $c;
    }
    $base = $text !== '' ? est_tokens_text($text, $ratio) : 0;
    $rest = $chars - mb_strlen($text, 'UTF-8');
    if ($rest > 0) {
        $base += (int)ceil($rest * 0.25); // tool_calls / 数组块序列化后基本是 ASCII 结构字符
    }
    return $base + TOKEN_MSG_OVERHEAD;
}

/**
 * 估算消息数组的累计 token 数。
 * @param array $messages chat messages
 * @param float|null $ratio 字符/token 校准系数
 */
function est_tokens_messages(array $messages, ?float $ratio = null): int
{
    $total = 0;
    foreach ($messages as $m) {
        $total += est_tokens_message($m, $ratio);
    }
    return $total;
}

/** 估算 tools 定义占用的 token（工具定义按 JSON 形态计入预算，见设计 5.2） */
function est_tokens_tools(mixed $tools, ?float $ratio = null): int
{
    if (!is_array($tools) || $tools === []) {
        return 0;
    }
    $json = json_encode($tools, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES | JSON_INVALID_UTF8_SUBSTITUTE);
    return est_tokens_text(is_string($json) ? $json : '', $ratio);
}

/** 只统计 system 消息的 token（判断「system 本身就撑爆预算」用） */
function est_tokens_system(array $messages, ?float $ratio = null): int
{
    $total = 0;
    foreach ($messages as $m) {
        if (is_array($m) && (string)($m['role'] ?? '') === 'system') {
            $total += est_tokens_message($m, $ratio);
        }
    }
    return $total;
}