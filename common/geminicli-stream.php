<?php
/**
 * Gemini Code Assist SSE → OpenAI chat SSE（protocol=gemini-cli 专用）
 *
 * 流式端点 streamGenerateContent?alt=sse 逐帧形如（标准 SSE，data 里再包一层 response）：
 *   data: {"response":{"candidates":[{"content":{"parts":[{"text":"..."}]}}]}}
 *   data: {"response":{"candidates":[{"content":{"parts":[]},"finishReason":"STOP"}],"usageMetadata":{...}}}
 * 因此必须按行缓冲（curl 回调给的是任意切块，半帧要留到下一块），空行才是事件边界。
 *
 * 响应语义（信封拆解/usage/finish/delta）在 common/geminicli-response.php；
 * 本文件只做「逐帧 → chat.completion.chunk」的拼装。
 *
 * 关联：common/geminicli-response.php、common/proxy-stream-pipe.php
 */
declare(strict_types=1);

require_once __DIR__ . '/geminicli-response.php';

/** 合成一个 chat.completion.chunk 的 SSE 帧 */
function geminicli_chunk(array $st, array $delta, ?string $finish, ?array $usage): string
{
    $obj = [
        'id'      => $st['id'],
        'object'  => 'chat.completion.chunk',
        'created' => $st['created'],
        'model'   => $st['model'],
        'choices' => [[
            'index'         => 0,
            'delta'         => count($delta) > 0 ? $delta : new stdClass(),
            'finish_reason' => $finish,
        ]],
    ];
    if ($usage !== null) {
        $obj['usage'] = $usage;
    }
    return 'data: ' . json_encode($obj, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES) . "\n\n";
}

/** 处理一帧已拼好的 data 文本；出错写 $streamErr 并返回空串 */
function geminicli_stream_frame(string $json, array &$st, ?string &$streamErr): string
{
    if ($json === '' || $json === '[DONE]') {
        return '';
    }
    $j = json_decode($json, true);
    if (!is_array($j)) {
        return '';
    }
    if (is_array($j['error'] ?? null)) {
        $streamErr = 'Gemini 上游返回错误：' . (string)($j['error']['message'] ?? '未知错误');
        return '';
    }
    $resp = geminicli_unwrap($j);
    if ($resp === null) {
        return '';
    }
    $d = geminicli_delta_from_response($resp, $st);
    $usage = geminicli_usage(is_array($resp['usageMetadata'] ?? null) ? $resp['usageMetadata'] : null);
    if (!$d['hasPart'] && $d['finish'] === null && $usage === null) {
        return '';
    }
    return geminicli_chunk($st, $d['delta'], $d['finish'], $usage);
}

/** 流式转换器：Code Assist SSE → chat SSE（按行缓冲，半帧留到下一块） */
function geminicli_stream_to_chat(?string &$streamErr, string $model = ''): callable
{
    $buf = '';
    $st = [
        'id'        => 'chatcmpl-' . bin2hex(random_bytes(8)),
        'created'   => time(),
        'model'     => $model,
        'toolIndex' => 0,
        'sawTool'   => false,
    ];
    return function (string $chunk) use (&$buf, &$st, &$streamErr): string {
        $buf .= $chunk;
        $out = '';
        $data = [];
        while (($pos = strpos($buf, "\n")) !== false) {
            $line = rtrim(substr($buf, 0, $pos), "\r");
            $buf = substr($buf, $pos + 1);
            if (strncmp($line, 'data:', 5) === 0) {
                $data[] = trim(substr($line, 5));
                continue;
            }
            if (trim($line) !== '' || count($data) === 0) {
                continue; // 空行才是事件边界；event:/id:/注释行按 SSE 规范忽略
            }
            $json = implode("\n", $data);
            $data = [];
            $out .= geminicli_stream_frame($json, $st, $streamErr);
            if ($streamErr !== null) {
                $buf = '';
                return $out;
            }
        }
        return $out;
    };
}

