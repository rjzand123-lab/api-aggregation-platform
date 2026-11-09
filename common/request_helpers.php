<?php
/**
 * 请求解析辅助函数
 */
declare(strict_types=1);

require_once __DIR__ . '/client-ip.php';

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

/**
 * 获取客户端真实 IP。
 * 未开 CDN 模式时等于 REMOTE_ADDR；开了 CDN 模式（cdn_mode=cloudflare/proxy）
 * 且来源在受信网段内时，改从 CDN 透传头取真实客户端地址（见 common/client-ip.php）。
 * 用途：IP 维度限速、注册/兑换审计、登录失败限速——这些都必须用真实 IP，
 * 否则套 CDN 后所有用户会挤在同一个边缘 IP 上。
 */
function client_ip(): string
{
    return client_ip_resolve();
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
