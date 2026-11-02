<?php
/**
 * OpenAI Responses 协议转换 - 响应转换与 SSE 工具
 * 非流式响应转换、响应对象构造、SSE 输出
 */
declare(strict_types=1);

/**
 * 把上游 chat 响应转换为 responses 响应（非流式）。
 * 思考模式：上游 message.reasoning_content → responses reasoning 输出项（summary_text）
 */
function responses_chat_to_response(array $chat): array
{
    $id = 'resp_' . bin2hex(random_bytes(8));
    $output = [];
    $choices = $chat['choices'] ?? [];
    if (is_array($choices) && isset($choices[0])) {
        $msg = $choices[0]['message'] ?? [];
        $text = (string)($msg['content'] ?? '');
        // 思考内容（DeepSeek 等上游的 reasoning_content）→ reasoning 输出项
        $reasoning = (string)($msg['reasoning_content'] ?? '');
        if ($reasoning !== '') {
            $output[] = [
                'id'      => 'rsn_' . bin2hex(random_bytes(8)),
                'type'    => 'reasoning',
                'summary' => [['type' => 'summary_text', 'text' => $reasoning]],
            ];
        }
        $output[] = [
            'id'      => 'msg_' . bin2hex(random_bytes(8)),
            'type'    => 'message',
            'role'    => (string)($msg['role'] ?? 'assistant'),
            'status'  => 'completed',
            'content' => [['type' => 'output_text', 'text' => $text, 'annotations' => []]],
        ];
    }
    return [
        'id'       => $id,
        'object'   => 'response',
        'created_at' => time(),
        'status'   => 'completed',
        'model'    => (string)($chat['model'] ?? ''),
        'output'   => $output,
        'usage'    => [
            'input_tokens'  => (int)($chat['usage']['prompt_tokens'] ?? 0),
            'output_tokens' => (int)($chat['usage']['completion_tokens'] ?? 0),
            'total_tokens'  => (int)($chat['usage']['total_tokens'] ?? 0),
        ],
    ];
}

/** 输出一条 SSE 事件 */
function responses_emit(string $event, array $data): void
{
    echo 'event: ' . $event . "\n";
    echo 'data: ' . json_encode($data, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES) . "\n\n";
    if (ob_get_level() > 0) {
        ob_flush();
    }
    flush();
}

/** 构造 responses 响应对象（用于 created/completed 事件） */
function responses_response_obj(string $id, string $status, array $output = []): array
{
    return [
        'id'         => $id,
        'object'     => 'response',
        'created_at' => time(),
        'status'     => $status,
        'model'      => '',
        'output'     => $output,
    ];
}
