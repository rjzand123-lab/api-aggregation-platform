<?php
/**
 * Anthropic /v1/messages/count_tokens 的本地估算
 * 不转发上游：count_tokens 只是客户端的预检，按字符近似即可，避免为此白打一次计费请求。
 */
declare(strict_types=1);

require_once __DIR__ . '/anthropic-request.php';

/**
 * 字符近似估 token：CJK 约 1 字/token，其余约 4 字符/token。
 * 与真实分词器有偏差，用于 count_tokens 应答与日志兜底足够。
 */
function anthropic_estimate_tokens(string $text): int
{
    if ($text === '') {
        return 0;
    }
    $cjk = preg_match_all('/[\x{3040}-\x{30ff}\x{3400}-\x{4dbf}\x{4e00}-\x{9fff}\x{ac00}-\x{d7af}]/u', $text);
    if ($cjk === false) {
        $cjk = 0; // 非法 UTF-8 序列，退化为纯长度估算
    }
    $rest = max(0, mb_strlen($text, 'UTF-8') - $cjk);
    return (int)round($cjk + $rest / 4);
}

/** 汇总 Anthropic 请求体里全部待计费文本（system + 消息文本 + 工具定义） */
function anthropic_request_text(array $body): string
{
    $parts = [anthropic_system_text($body['system'] ?? null)];
    foreach ((array)($body['messages'] ?? []) as $m) {
        if (is_array($m)) {
            $parts[] = anthropic_text_of($m['content'] ?? '');
        }
    }
    $tools = $body['tools'] ?? null;
    if (is_array($tools)) {
        $parts[] = (string)json_encode($tools, JSON_UNESCAPED_UNICODE);
    }
    return implode("\n", array_filter($parts, static fn($s) => $s !== ''));
}

/** 返回 count_tokens 应答体（Anthropic 只要求 input_tokens 一个字段） */
function anthropic_count_tokens_response(array $body): array
{
    return ['input_tokens' => max(1, anthropic_estimate_tokens(anthropic_request_text($body)))];
}
