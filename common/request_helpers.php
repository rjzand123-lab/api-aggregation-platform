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

/**
 * 编码发往上游的请求体（JSON）。
 *
 * 背景：messages 里可能混入非法 UTF-8（读二进制文件、终端乱码、截断的多字节字符等）。
 * PHP 的 json_encode 遇到非法 UTF-8 会**返回 false**，而老代码写成 `(string)json_encode(...)`，
 * false 转字符串就是空串 —— 等于把空 body 发给上游，上游回
 * `{"code":"InvalidParameter","message":"inference request is invalid"}`。
 * 表现就是「同样是聊天，有的过有的 400」，且带毒内容会一直在对话历史里，后续请求全挂。
 *
 * 处理：优先用 JSON_INVALID_UTF8_SUBSTITUTE（把坏字节替换成 U+FFFD）编码；
 * 仍失败则递归清洗字符串再试；最后仍失败抛异常——绝不静默发空 body。
 *
 * @throws RuntimeException 编码彻底失败（INF/NAN、递归引用等）
 */
function json_encode_body(array $payload): string
{
    $flags = JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES | JSON_INVALID_UTF8_SUBSTITUTE;
    $out = json_encode($payload, $flags);
    if ($out === false) {
        $out = json_encode(json_scrub_utf8($payload), $flags);
    }
    if ($out === false) {
        throw new RuntimeException('请求体编码失败：' . json_last_error_msg());
    }
    return $out;
}

/** 递归把字符串里的非法 UTF-8 替换为 U+FFFD（数组按键递归，其它类型原样返回）。 */
function json_scrub_utf8(mixed $v): mixed
{
    if (is_string($v)) {
        return function_exists('mb_scrub')
            ? mb_scrub($v, 'UTF-8')
            : (string)iconv('UTF-8', 'UTF-8//IGNORE', $v);
    }
    if (is_array($v)) {
        $out = [];
        foreach ($v as $k => $item) {
            $out[$k] = json_scrub_utf8($item);
        }
        return $out;
    }
    return $v;
}
