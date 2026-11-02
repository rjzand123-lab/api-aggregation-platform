<?php
/**
 * Anthropic Messages SSE → chat SSE 流式转换器
 * 上游是 Anthropic 时先归一成 chat 帧，复读检测/token 统计/responses 转换都照旧在 chat 上做。
 */
declare(strict_types=1);

require_once __DIR__ . '/anthropic-stream-events.php';

/**
 * 返回流式转换回调：吃 Anthropic SSE 原始 chunk，返回等价 chat SSE 文本（可为空串）。
 * @param string|null $streamErr 引用：上游以 error 事件终止时写入错误原因
 */
function anthropic_stream_to_chat(?string &$streamErr = null): callable
{
    $st = [
        'buf' => '', 'id' => 'chatcmpl-' . bin2hex(random_bytes(6)), 'created' => time(),
        'model' => '', 'finish' => '', 'inTokens' => 0, 'outTokens' => 0,
        'toolMap' => [], 'nextTool' => 0, 'ended' => false,
    ];
    $streamErr = null;
    return function ($chunk) use (&$st, &$streamErr): string {
        // 特殊信号：空字符串表示流结束，处理残留缓冲并补末帧
        if ($chunk === '') {
            if ($st['ended']) {
                return '';
            }
            // 处理残留缓冲（可能是不完整的最后一帧）
            if (trim($st['buf']) !== '') {
                $raw = trim($st['buf']);
                $st['buf'] = '';
                // 尝试解析残留数据
                $event = '';
                $data = '';
                foreach (explode("\n", $raw) as $line) {
                    if (strncmp($line, 'event:', 6) === 0) {
                        $event = trim(substr($line, 6));
                    } elseif (strncmp($line, 'data:', 5) === 0) {
                        $data .= trim(substr($line, 5));
                    }
                }
                if ($data !== '' && $data !== '[DONE]') {
                    $j = json_decode($data, true);
                    if (is_array($j)) {
                        if ($event === '') {
                            $event = (string)($j['type'] ?? '');
                        }
                        anthropic_in_event($st, $event, $j, $streamErr);
                    }
                }
            }
            // 如果还没结束，补一个带 stop 的末帧
            if (!$st['ended']) {
                return anthropic_in_stop($st);
            }
            return '';
        }
        $st['buf'] .= (string)$chunk;
        $out = '';
        while (($pos = strpos($st['buf'], "\n\n")) !== false) {
            $raw = substr($st['buf'], 0, $pos);
            $st['buf'] = substr($st['buf'], $pos + 2);
            $out .= anthropic_in_frame($st, $raw, $streamErr);
        }
        return $out;
    };
}
