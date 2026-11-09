<?php
/**
 * Kiro AWS Event Stream 帧解析（protocol=kiro 专用）
 *
 * 帧格式（大端）：
 *   4B totalLen | 4B headersLen | 4B preludeCRC | headers | payload | 4B messageCRC
 * header 项：1B nameLen | name | 1B type(7=string) | 2B valueLen | value
 *
 * 只做「字节帧 → 归一事件」，不涉及 OpenAI 形状：转换见 common/kiro-stream.php。
 * 容错：不校验 CRC（只读不验签）；半帧返回 null 由调用方留到下一块；
 * 长度字段异常返回 ok=false，调用方终止并上报，避免按错误长度无限等待。
 *
 * 事件类型：assistantResponseEvent（正文）、toolUseEvent（工具，分 name/input/stop
 * 多帧）、messageMetadataEvent（收尾）；流内异常由 `:message-type=exception` 表示。
 *
 * 关联：common/kiro-stream.php、common/kiro-upstream.php
 */
declare(strict_types=1);

/** 单帧上限 16MiB，超出的长度字段视为损坏 */
const KIRO_FRAME_MAX = 16777216;

/**
 * 解析一帧。
 * @return array{ok:bool,headers?:array,payload?:string,next?:int,reason?:string}|null
 *         null = 数据不足（半帧，等下一块）
 */
function kiro_frame_parse(string $buf, int $off): ?array
{
    if (strlen($buf) - $off < 12) {
        return null;
    }
    $h = unpack('Ntotal/Nheaders', substr($buf, $off, 8));
    $total = (int)($h['total'] ?? 0);
    $hl    = (int)($h['headers'] ?? 0);
    if ($total < 16 || $total > KIRO_FRAME_MAX || $hl < 0 || $hl > $total - 16) {
        return ['ok' => false, 'reason' => 'bad_length'];
    }
    if (strlen($buf) - $off < $total) {
        return null;
    }
    $payloadLen = $total - 12 - $hl - 4;
    return [
        'ok'      => true,
        'headers' => kiro_parse_headers(substr($buf, $off + 12, $hl)),
        'payload' => $payloadLen > 0 ? substr($buf, $off + 12 + $hl, $payloadLen) : '',
        'next'    => $off + $total,
    ];
}

/** 解析 header 块；只取字符串类型（type=7），其它类型跳过 */
function kiro_parse_headers(string $raw): array
{
    $out = [];
    $p = 0;
    $n = strlen($raw);
    while ($p < $n) {
        $nameLen = ord($raw[$p]);
        $p++;
        if ($nameLen === 0 || $p + $nameLen + 3 > $n) {
            break;
        }
        $name = substr($raw, $p, $nameLen);
        $p += $nameLen;
        $type = ord($raw[$p]);
        $p++;
        $vlen = unpack('n', substr($raw, $p, 2))[1] ?? 0;
        $p += 2;
        if ($p + $vlen > $n) {
            break;
        }
        $val = substr($raw, $p, $vlen);
        $p += $vlen;
        if ($type === 7) {
            $out[$name] = $val;
        }
    }
    return $out;
}

/** 一帧 → 归一事件：text / tool / meta / error / ignore */
function kiro_frame_event(array $frame): array
{
    $h = is_array($frame['headers'] ?? null) ? $frame['headers'] : [];
    $type = (string)($h[':message-type'] ?? '');
    if ($type === 'exception' || $type === 'error') {
        $doc = json_decode((string)($frame['payload'] ?? ''), true);
        $name = (string)($h[':exception-type'] ?? $h[':error-code'] ?? 'unknown');
        $msg  = is_array($doc) ? (string)($doc['message'] ?? $doc['Message'] ?? '') : '';
        return ['type' => 'error', 'message' => 'Kiro 上游异常 ' . $name . ($msg !== '' ? '：' . mb_substr($msg, 0, 200) : '')];
    }
    $ev = (string)($h[':event-type'] ?? '');
    $doc = json_decode((string)($frame['payload'] ?? ''), true);
    if (!is_array($doc)) {
        return ['type' => 'ignore'];
    }
    if ($ev === 'assistantResponseEvent') {
        $content = (string)($doc['content'] ?? '');
        return $content !== '' ? ['type' => 'text', 'content' => $content] : ['type' => 'ignore'];
    }
    if ($ev === 'toolUseEvent') {
        return ['type' => 'tool', 'data' => $doc];
    }
    if ($ev === 'messageMetadataEvent') {
        return ['type' => 'meta'];
    }
    return ['type' => 'ignore'];
}

/** toolUseEvent 的增量参数：dict 序列化，字符串原样 */
function kiro_tool_input(array $doc): string
{
    $in = $doc['input'] ?? '';
    if (is_array($in)) {
        return count($in) > 0 ? (string)json_encode($in, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES) : '';
    }
    return is_string($in) ? $in : (is_scalar($in) ? (string)$in : '');
}
