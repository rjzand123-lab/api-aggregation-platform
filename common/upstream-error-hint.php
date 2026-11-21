<?php
/**
 * 上游错误体 → 一句话提示（给客户端错误文案用）
 *
 * 目的：网关一律返回「上游返回 HTTP 400」时，用户/日志看不出真正原因
 * （模型参数不对、tools schema 不对、上下文超限…）。这里从上游响应体里
 * 尽力提取可读信息，供 proxy-retry 拼进错误文案；提取不到就退回截断原文。
 *
 * 支持的形状：
 *   - 纯 JSON：{"message":"..."} / {"error":{"message":"..."}}
 *   - Trae/Qoder 等 SSE：event:error + data:{"code":..,"message":".."}
 *   - iFlow：HTTP200 + {"status":"434","msg":"..."}
 *
 * 关联：common/proxy-retry.php（调用方）、common/proxy-request-once.php（提供原始 body）。
 */
declare(strict_types=1);

/** 从上游错误体提取可读提示（去重/截断；无可用信息返回空串） */
function upstream_fail_hint(mixed $body, int $limit = 200): string
{
    $raw = is_string($body) ? trim($body) : '';
    if ($raw === '') {
        return '';
    }
    // SSE 错误帧：只取 event:error 那一帧的 data
    if (str_contains($raw, 'event:error')) {
        foreach (preg_split('/\R\R/', $raw) ?: [] as $frame) {
            if (!str_contains($frame, 'event:error')) {
                continue;
            }
            $data = '';
            foreach (preg_split('/\R/', $frame) ?: [] as $line) {
                if (str_starts_with(ltrim($line), 'data:')) {
                    $data .= trim(substr(ltrim($line), 5));
                }
            }
            $j = json_decode($data, true);
            if (is_array($j)) {
                $msg = $j['message'] ?? ($j['error']['message'] ?? null);
                if (is_string($msg) && $msg !== '') {
                    return mb_substr($msg, 0, $limit);
                }
            }
        }
    }
    $j = json_decode($raw, true);
    if (is_array($j)) {
        foreach (['message', 'msg'] as $k) {
            if (is_string($j[$k] ?? null) && $j[$k] !== '') {
                return mb_substr($j[$k], 0, $limit);
            }
        }
        if (is_string($j['error']['message'] ?? null) && $j['error']['message'] !== '') {
            return mb_substr($j['error']['message'], 0, $limit);
        }
    }
    // 兜底：去标签 + 压空白 + 截断（避免把整段 HTML/JSON 塞给客户端）
    $txt = trim((string)preg_replace('/\s+/u', ' ', strip_tags($raw)));
    return mb_substr($txt, 0, $limit);
}
