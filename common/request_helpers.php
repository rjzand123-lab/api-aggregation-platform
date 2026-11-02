<?php
/**
 * 请求解析辅助函数
 */
declare(strict_types=1);

/** 读取并解析 JSON 请求体，失败返回 null */
function json_body(): ?array
{
    $raw = file_get_contents('php://input');
    if ($raw === false || $raw === '') {
        return null;
    }
    $data = json_decode($raw, true);
    return is_array($data) ? $data : null;
}

/** 获取客户端IP（简单版） */
function client_ip(): string
{
    return $_SERVER['REMOTE_ADDR'] ?? '';
}

/** 统计 messages 里文本总字符数（近似计费量） */
function prompt_chars(array $body): int
{
    $total = 0;
    $msgs = $body['messages'] ?? [];
    if (!is_array($msgs)) {
        return 0;
    }
    foreach ($msgs as $m) {
        if (is_array($m)) {
            $content = $m['content'] ?? '';
            if (is_array($content)) {
                foreach ($content as $part) {
                    if (is_array($part)) {
                        $total += mb_strlen((string)($part['text'] ?? ''), 'UTF-8');
                    }
                }
            } else {
                $total += mb_strlen((string)$content, 'UTF-8');
            }
        }
    }
    return $total;
}
