<?php
/**
 * Trae SSE 解析原语（纯函数，protocol=trae 专用）
 *
 * 从 common/trae-stream.php 拆出：文本清洗、工具调用归一、SSE 帧解析、
 * chat chunk 构造都是无状态纯函数，单独成文件便于单测并保持主文件 ≤200 行。
 *
 * 关联：common/trae-stream.php（流式转换器）、common/trae-aggregate.php（非流式聚合）
 */
declare(strict_types=1);

/**
 * 清洗 Trae agent 模板残留标记。
 * 只在**明确出现** <|FunctionCallBegin|> 原生标记时才动手，避免误删正常正文
 * （带 tools 时模型走结构化 tool_calls，正文里不会出现这些标记）。
 */
function trae_sanitize_text(string $text): string
{
    if (str_contains($text, '<|FunctionCallBegin|>')) {
        $text = preg_replace('/<\|FunctionCallBegin\|>[\s\S]*?<\|FunctionCallEnd\|>/', '', $text) ?? $text;
        $text = preg_replace('/<\|FunctionCallBegin\|>[\s\S]*$/', '', $text) ?? $text;
    }
    return $text;
}

/**
 * 上游 tool_calls → OpenAI function 形状。
 * 分片规则：id/type/name 非空才下发，arguments 恒保留（含空串）。
 */
function trae_normalize_tool_calls(array $raw, bool &$sawToolCall): array
{
    $out = [];
    foreach ($raw as $tc) {
        if (!is_array($tc)) {
            continue;
        }
        $fc = is_array($tc['function_call'] ?? null) ? $tc['function_call']
            : (is_array($tc['function'] ?? null) ? $tc['function'] : []);
        $entry = ['index' => is_int($tc['index'] ?? null) ? $tc['index'] : 0];
        if (is_string($tc['id'] ?? null) && $tc['id'] !== '') {
            $entry['id'] = $tc['id'];
        }
        if (is_string($tc['type'] ?? null) && $tc['type'] !== '') {
            $entry['type'] = $tc['type'];
        }
        $fn = [];
        $name = trim((string)($fc['name'] ?? ''));
        if ($name !== '') {
            $fn['name'] = $name;
        }
        $args = $fc['arguments'] ?? '';
        $fn['arguments'] = is_string($args) ? $args : (string)json_encode($args, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES);
        $entry['function'] = $fn;
        $out[] = $entry;
        $sawToolCall = true;
    }
    return $out;
}

/** 解析一个 SSE 帧（event: / data: 多行），返回 [event名, data数组或原始串] */
function trae_parse_frame(string $frame): array
{
    $event = 'message';
    $lines = [];
    foreach (preg_split('/\r?\n/', $frame) ?: [] as $line) {
        if (str_starts_with($line, 'event:')) {
            $event = trim(substr($line, 6));
        } elseif (str_starts_with($line, 'data:')) {
            $lines[] = ltrim(substr($line, 5), ' ');
        }
    }
    $raw = implode("\n", $lines);
    if ($raw === '') {
        return [$event, null];
    }
    $j = json_decode($raw, true);
    return [$event, is_array($j) ? $j : $raw];
}

/** 构造一个标准 chat chunk 的 SSE 文本 */
function trae_chunk(array $delta, ?string $finishReason, array $meta, ?array $usage = null): string
{
    $frame = [
        'id'      => (string)($meta['id'] ?? ''),
        'object'  => 'chat.completion.chunk',
        'created' => (int)($meta['created'] ?? 0),
        'model'   => (string)($meta['model'] ?? ''),
        'choices' => [['index' => 0, 'delta' => $delta, 'finish_reason' => $finishReason]],
    ];
    if ($finishReason !== null && $usage !== null) {
        $frame['usage'] = $usage;
    }
    return 'data: ' . json_encode($frame, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES) . "\n\n";
}

/**
 * 上游 error 事件 → 可直接展示的文案。
 * Trae 的 4011 = 账号/IP 触发限流（原文是英文），补中文动作提示，避免用户以为是网关坏了。
 */
function trae_error_text(array $data): string
{
    $msg = (string)($data['message'] ?? 'Trae 上游返回错误');
    $code = (int)($data['code'] ?? 0);
    if ($code === 4011) {
        return 'Trae 上游限流（4011）：账号请求过于频繁，请稍后重试（关闭桌面端 Trae 或等待几分钟）';
    }
    return $code > 0 ? ('Trae 上游错误（' . $code . '）：' . $msg) : $msg;
}
