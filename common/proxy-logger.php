<?php
/**
 * 代理日志记录：记录请求日志、更新密钥计数、更新源计数
 *
 * 请求体/上游响应体不再直接写库：由 common/payload-store.php 压缩落盘到
 * runtime/logs/payload/，库里只留相对路径 payload_path；
 * 落盘失败则降级为老逻辑（截断 65535 写 MEDIUMTEXT）并记告警（common/payload-alert.php）。
 */
declare(strict_types=1);

require_once __DIR__ . '/router.php';
require_once __DIR__ . '/proxy-config.php';
require_once __DIR__ . '/payload-store.php';
require_once __DIR__ . '/payload-alert.php';

/**
 * 更新某上游密钥的计数（成功/失败/总请求）。
 * 成功清零连续失败，失败累加。
 * 注意：HTTP 429（上游限流）只计请求数、不累加连续失败——限流是源级别状态而非 key 失效，
 *      否则重试几轮后 key 会被误降级跳过，429 挂起重试打不满上限就提前放弃。
 */
function source_key_count(int $keyId, bool $success, int $http = 200): void
{
    if ($success) {
        db()->prepare('UPDATE source_keys SET success_count = success_count + 1, request_count = request_count + 1, consecutive_fail = 0, last_used = NOW() WHERE id = ?')->execute([$keyId]);
    } elseif ($http === 429) {
        // 限流：只计请求数，不累计失败/降级，等上游放行后重试仍可用
        db()->prepare('UPDATE source_keys SET request_count = request_count + 1, last_used = NOW() WHERE id = ?')->execute([$keyId]);
    } else {
        db()->prepare('UPDATE source_keys SET fail_count = fail_count + 1, request_count = request_count + 1, consecutive_fail = consecutive_fail + 1, last_used = NOW() WHERE id = ?')->execute([$keyId]);
    }
}

/** 记录日志 + 更新源计数（含token统计：输入/输出/命中缓存；sourceKey=实际使用的上游密钥记录；body=完整请求JSON调试用） */
function log_request(?array $client, ?array $source, ?array $sourceKey, string $model, bool $stream, bool $success, int $http, int $ms, int $chars, string $error, array $tokens = [], ?string $body = null, ?string $requestedAt = null, ?string $errorBody = null): void
{
    // 载荷落盘：请求体 + 上游响应体压缩写文件（runtime/logs/payload/，DB 只存相对路径）
    // 落盘失败 → 降级：按老逻辑截断 65535 写库（保证日志行不丢），并记告警供后台提醒；
    // 落盘恢复成功 → payload_alert_clear() 自动清除告警，重新走文件。
    $payloadPath = null;
    $dbBody = $body !== null ? mb_substr($body, 0, 65535, 'UTF-8') : null;
    $dbErrorBody = $errorBody !== null ? mb_substr($errorBody, 0, 65535, 'UTF-8') : null;
    if ($body !== null || $errorBody !== null) {
        $w = payload_write($body, $errorBody);
        if ($w['path'] !== null) {
            $payloadPath = $w['path'];
            $dbBody = null;          // 已落盘：不再往库里塞大文本
            $dbErrorBody = null;
            payload_alert_clear();   // 落盘恢复 → 自动清除降级告警（无降级时仅一次主键查询）
        } else {
            payload_alert_mark((string)($w['error'] ?? '未知原因'));
        }
    }
    db()->prepare(
        'INSERT INTO request_logs (client_key_id, source_id, source_key_id, source_key_note, model, stream, status, status_code, response_ms, prompt_chars, error_message, prompt_tokens, completion_tokens, cached_tokens, request_body, upstream_error, payload_path, requested_at)
         VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)'
    )->execute([
        $client ? (int)$client['id'] : null,
        $source ? (int)$source['id'] : null,
        $sourceKey ? (int)$sourceKey['id'] : null,
        $sourceKey ? mb_substr((string)($sourceKey['note'] ?? ''), 0, 100, 'UTF-8') : '',
        mb_substr($model, 0, 100, 'UTF-8'),
        $stream ? 1 : 0,
        $success ? 1 : 0,
        $http,
        $ms,
        $chars,
        mb_substr($error, 0, 500, 'UTF-8'),
        (int)($tokens['prompt'] ?? 0),
        (int)($tokens['completion'] ?? 0),
        (int)($tokens['cached'] ?? 0),
        $dbBody,
        $dbErrorBody,
        $payloadPath,
        $requestedAt !== null ? $requestedAt : date('Y-m-d H:i:s'),
    ]);
    // 全站累计 token（独立表 usage_totals：清空 request_logs 不影响累计；BIGINT 无上限）
    if ($success) {
        $tokSum = (int)($tokens['prompt'] ?? 0) + (int)($tokens['completion'] ?? 0) + (int)($tokens['cached'] ?? 0);
        if ($tokSum > 0) {
            db()->prepare(
                'INSERT INTO usage_totals (id, total_tokens) VALUES (1, ?)
                 ON DUPLICATE KEY UPDATE total_tokens = total_tokens + ?'
            )->execute([$tokSum, $tokSum]);
        }
    }
    if ($client) {
        db()->prepare('UPDATE client_keys SET request_count = request_count + 1 WHERE id = ?')->execute([(int)$client['id']]);
    }
    // 源累计（总请求 / 成功 / 失败）
    if ($source && !empty($source['id'])) {
        $col = $success ? 'success_count' : 'fail_count';
        db()->prepare("UPDATE api_sources SET request_count = request_count + 1, {$col} = {$col} + 1 WHERE id = ?")->execute([(int)$source['id']]);
    }
    // 上游密钥计数：此前在 attempt 回调内调用，现已移至此
    // 确保 fastcgi_finish_request() 之后才执行，不阻塞客户端响应
    if ($sourceKey) {
        source_key_count((int)$sourceKey['id'], $success, $http);
    }
}
