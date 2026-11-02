<?php
/**
 * OpenAI Responses 协议转换 - 流式转换
 * 流式转换器：接收上游 chat SSE 的原始 chunk，输出 responses 事件流
 */
declare(strict_types=1);

function _responses_stream_done(string $responseId, string $reasoningId, string $outputId, string $fullText, string $fullReason): void
{
    $finalItems = [];
    if ($fullReason !== '') {
        $finalItems[] = [
            'id' => $reasoningId, 'type' => 'reasoning',
            'summary' => [['type' => 'summary_text', 'text' => $fullReason]],
        ];
    }
    $finalItems[] = [
        'id' => $outputId, 'type' => 'message', 'role' => 'assistant',
        'status' => 'completed',
        'content' => [['type' => 'output_text', 'text' => $fullText, 'annotations' => []]],
    ];
    
    responses_emit('response.output_text.done', [
        'type' => 'response.output_text.done',
        'item_id' => $outputId, 'output_index' => count($finalItems) - 1, 'content_index' => 0,
        'text' => $fullText,
    ]);
    responses_emit('response.content_part.done', [
        'type' => 'response.content_part.done',
        'item_id' => $outputId, 'output_index' => count($finalItems) - 1, 'content_index' => 0,
        'part' => ['type' => 'output_text', 'text' => $fullText, 'annotations' => []],
    ]);
    responses_emit('response.output_item.done', [
        'type' => 'response.output_item.done',
        'output_index' => count($finalItems) - 1,
        'item' => $finalItems[count($finalItems) - 1],
    ]);
    responses_emit('response.completed', [
        'type' => 'response.completed',
        'response' => responses_response_obj($responseId, 'completed', $finalItems),
    ]);
    responses_emit('response.done', [
        'type' => 'response.done',
        'response' => responses_response_obj($responseId, 'completed', $finalItems),
    ]);
    echo "data: [DONE]\n\n";
}

function _responses_stream_started(string $responseId, string $outputId): void
{
    responses_emit('response.created', [
        'type' => 'response.created',
        'response' => responses_response_obj($responseId, 'in_progress'),
    ]);
    responses_emit('response.output_item.added', [
        'type' => 'response.output_item.added',
        'output_index' => 0, 'item_id' => $outputId,
        'item' => ['id' => $outputId, 'type' => 'message', 'role' => 'assistant', 'status' => 'in_progress', 'content' => []],
    ]);
    responses_emit('response.content_part.added', [
        'type' => 'response.content_part.added',
        'item_id' => $outputId, 'output_index' => 0, 'content_index' => 0,
        'part' => ['type' => 'output_text', 'text' => '', 'annotations' => []],
    ]);
}

function _responses_stream_reasoning(string $reasoningId, bool &$reasonAdded, string &$fullReason, string $reasonDelta): void
{
    if (!$reasonAdded) {
        $reasonAdded = true;
        responses_emit('response.output_item.added', [
            'type' => 'response.output_item.added',
            'output_index' => 0, 'item_id' => $reasoningId,
            'item' => ['id' => $reasoningId, 'type' => 'reasoning', 'summary' => []],
        ]);
    }
    $fullReason .= $reasonDelta;
    responses_emit('response.reasoning_summary_text.delta', [
        'type' => 'response.reasoning_summary_text.delta',
        'item_id' => $reasoningId, 'output_index' => 0, 'content_index' => 0,
        'delta' => $reasonDelta,
    ]);
}

function _responses_stream_parse_data(string $raw): ?string
{
    foreach (explode("\n", $raw) as $line) {
        if (strncmp($line, 'data:', 5) === 0) {
            return trim(substr($line, 5));
        }
    }
    return null;
}

function _responses_stream_handle_delta(
    string $data,
    bool &$started,
    string $responseId,
    string $outputId,
    string $reasoningId,
    bool &$reasonAdded,
    string &$fullReason,
    int &$seq,
    string &$fullText
): void {
    $j = json_decode($data, true);
    if (!is_array($j)) {
        return;
    }
    
    $delta = $j['choices'][0]['delta'] ?? [];
    if (!is_array($delta)) {
        return;
    }
    
    $textDelta = $delta['content'] ?? null;
    $reasonDelta = $delta['reasoning_content'] ?? null;

    if (!$started) {
        $started = true;
        _responses_stream_started($responseId, $outputId);
    }

    if ($reasonDelta !== null && $reasonDelta !== '') {
        _responses_stream_reasoning($reasoningId, $reasonAdded, $fullReason, (string)$reasonDelta);
    }
    
    if ($textDelta === null || $textDelta === '') {
        return;
    }
    
    $textDelta = (string)$textDelta;
    $seq++;
    $fullText .= $textDelta;
    responses_emit('response.output_text.delta', [
        'type' => 'response.output_text.delta',
        'item_id' => $outputId, 'output_index' => 0, 'content_index' => 0,
        'sequence_number' => $seq, 'delta' => $textDelta,
    ]);
}

/**
 * 流式转换器：返回一个回调，接收上游 chat SSE 的原始 chunk，输出 responses 事件流。
 */
function responses_stream(): callable
{
    $buf       = '';
    $started   = false;
    $tailSent  = false;
    $responseId = 'resp_' . bin2hex(random_bytes(8));
    $reasoningId = 'rsn_' . bin2hex(random_bytes(8));
    $outputId  = 'msg_' . bin2hex(random_bytes(8));
    $contentId = 'cpt_' . bin2hex(random_bytes(8));
    $seq       = 0;
    $fullText  = '';
    $fullReason = '';
    $reasonAdded = false;

    return function ($chunk) use (
        &$buf, &$started, &$tailSent, &$responseId, &$reasoningId, &$outputId, &$contentId, &$seq, &$fullText, &$fullReason, &$reasonAdded
    ): int {
        $buf .= $chunk;
        while (($pos = strpos($buf, "\n\n")) !== false) {
            $raw = substr($buf, 0, $pos);
            $buf = substr($buf, $pos + 2);
            
            $data = _responses_stream_parse_data($raw);
            if ($data === null || $data === '') {
                continue;
            }
            
            if ($data === '[DONE]') {
                if (!$tailSent) {
                    $tailSent = true;
                    _responses_stream_done($responseId, $reasoningId, $outputId, $fullText, $fullReason);
                }
                return strlen($chunk);
            }
            
            _responses_stream_handle_delta($data, $started, $responseId, $outputId, $reasoningId, $reasonAdded, $fullReason, $seq, $fullText);
        }
        return strlen($chunk);
    };
}
