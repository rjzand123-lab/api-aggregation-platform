<?php
/**
 * Trae SSE 事件流 → OpenAI chat 形状（protocol=trae 专用）
 *
 * 上游事件（event: 行 + data: JSON）：
 *   output       {response, reasoning_content, tool_calls:[{index,id,type,
 *                 function_call:{name,arguments}}]}
 *   token_usage  {prompt_tokens, completion_tokens, total_tokens}
 *   error        {message}
 *   done         {finish_reason}
 *
 * 与 OpenAI 的差异（必须转换，否则工具调用被丢、正文漏出 agent 标记）：
 *   - tool_calls 字段名是 function_call，且分片下发：id/name 只在首片，
 *     后续片只有 index + arguments，不能按"无名"丢弃
 *   - 有工具调用时上游仍报 finish_reason:"stop"，须改写成 "tool_calls"
 *   - 没带 tools 时模型会自造 <|FunctionCallBegin|> 标记漏进正文，需清洗
 *   - 上游可能只发 error 就断流，须记 lastErrorHint 在兜底收尾时补可见提示
 *
 * 本文件只放流式转换器；解析原语见 trae-stream-util.php，非流式聚合见 trae-aggregate.php。
 * 关联：common/trae-upstream.php、common/proxy-stream-pipe.php
 */
declare(strict_types=1);

require_once __DIR__ . '/trae-stream-util.php';

/**
 * 流式转换器：Trae SSE → OpenAI chat SSE。
 * 业务错误（error 事件）写入 $streamErr，由上游管道按失败上报。
 *
 * 转换器的「空 chunk」调用是流结束钩子（proxy-request-once.php 用
 * $anthropicConverter('') 刷新残留缓冲）：此时若上游没给 done，补一段可见
 * 提示 + finish_reason 帧 + [DONE]，避免客户端把"说一半"当完整回答。
 *
 * @param string $modelHint 对外模型名
 */
function trae_stream_to_chat(?string &$streamErr, string $modelHint = ''): callable
{
    $buf = '';
    $id = 'chatcmpl-trae-' . bin2hex(random_bytes(8));
    $created = time();
    $usage = null;
    $sawToolCall = false;
    $sawContent = false;
    $lastErrorHint = '';
    $finished = false;
    $finalized = false;
    $meta = ['id' => $id, 'created' => $created, 'model' => $modelHint];

    /** 把一个上游事件翻成 chat SSE 文本 */
    $emit = function (string $event, $data) use (&$streamErr, &$usage, &$sawToolCall, &$sawContent, &$lastErrorHint, &$finished, &$meta): string {
        if ($finished) {
            return '';
        }
        if (!is_array($data)) {
            return '';
        }
        if ($event === 'output') {
            $out = '';
            $reasoning = (string)($data['reasoning_content'] ?? '');
            if ($reasoning !== '') {
                $out .= trae_chunk(['reasoning_content' => $reasoning], null, $meta);
            }
            $raw = (string)($data['response'] ?? '');
            if ($raw !== '') {
                $content = trae_sanitize_text($raw);
                if ($content !== '') {
                    $sawContent = true;
                    $out .= trae_chunk(['content' => $content], null, $meta);
                }
            }
            if (!empty($data['tool_calls']) && is_array($data['tool_calls'])) {
                $calls = trae_normalize_tool_calls($data['tool_calls'], $sawToolCall);
                if ($calls !== []) {
                    $sawContent = true;
                    $out .= trae_chunk(['tool_calls' => $calls], null, $meta);
                }
            }
            return $out;
        }
        if ($event === 'token_usage') {
            $usage = [
                'prompt_tokens'     => (int)($data['prompt_tokens'] ?? 0),
                'completion_tokens' => (int)($data['completion_tokens'] ?? 0),
                'total_tokens'      => (int)($data['total_tokens'] ?? 0),
            ];
            return '';
        }
        if ($event === 'error') {
            $msg = trae_error_text($data);
            $lastErrorHint = $msg;
            // 还没产出任何正文/工具调用 → 整条请求就是失败（上下文超限 4026、限流 4011 等）：
            // 置 $streamErr 让上游管道按失败上报，而不是把错误写进正文伪装成「成功回答」。
            // 已经有正文时保持原行为：把错误追加到正文尾部，保住已生成的内容。
            if (!$sawContent) {
                $streamErr = $msg;
                $finished = true; // 不再输出 finish 帧，避免客户端把空回答当完成
                return '';
            }
            return trae_chunk(['content' => "\n\n[Trae 错误] " . $msg], null, $meta);
        }
        if ($event === 'done') {
            $finished = true;
            $reason = $sawToolCall ? 'tool_calls' : (string)($data['finish_reason'] ?? 'stop');
            return trae_chunk([], $reason, $meta, $usage) . "data: [DONE]\n\n";
        }
        return '';
    };

    return function (string $chunk) use (&$buf, &$emit, &$finished, &$finalized, &$lastErrorHint, &$sawToolCall, &$usage, &$meta): string {
        // 流结束钩子：空 chunk 且未收到 done → 补齐收尾帧（只补一次）
        if ($chunk === '' && !$finalized) {
            $finalized = true;
            if ($finished) {
                return '';
            }
            $finished = true;
            $out = '';
            if ($lastErrorHint !== '') {
                $out .= trae_chunk(['content' => "\n\n[Trae 提示] " . mb_substr($lastErrorHint, 0, 200)], null, $meta);
            }
            $out .= trae_chunk([], $sawToolCall ? 'tool_calls' : 'stop', $meta, $usage);
            $out .= "data: [DONE]\n\n";
            return $out;
        }
        $buf .= $chunk;
        $out = '';
        while (($pos = strpos($buf, "\n\n")) !== false) {
            $frame = substr($buf, 0, $pos);
            $buf = substr($buf, $pos + 2);
            [$event, $data] = trae_parse_frame($frame);
            if ($data !== null) {
                $out .= $emit($event, $data);
            }
        }
        // 尾部残帧：最后一个事件可能没有尾随空行（被截断的流尤其常见）
        if ($chunk === '' && trim($buf) !== '') {
            [$event, $data] = trae_parse_frame($buf);
            $buf = '';
            if ($data !== null) {
                $out .= $emit($event, $data);
            }
        }
        return $out;
    };
}
