<?php
/**
 * 代理日志记录：记录请求日志、更新密钥计数、更新源计数
 *
 * 请求体/上游响应体不再直接写库：由 common/payload-store.php 压缩落盘到
 * runtime/logs/payload/，库里只留相对路径 payload_path；
 * 是否记录由 settings.payload_log 决定（默认关闭，后台系统设置可开）；
 * 落盘失败则降级为库内保存（超 2MB 分段，绝不截断）并记告警（common/payload-alert.php）。
 */
declare(strict_types=1);

require_once __DIR__ . '/router.php';
require_once __DIR__ . '/proxy-config.php';
require_once __DIR__ . '/payload-store.php';
require_once __DIR__ . '/payload-alert.php';
require_once __DIR__ . '/quality-log.php';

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
    } elseif ($http === 400 || $http === 404 || $http === 413 || $http === 422 || ($http >= 200 && $http < 300)) {
        // 客户端/内容类错误（参数不对、上下文超限 4026、限流 4011 等「HTTP 200 + error 信封」）：
        // 是这次请求的问题，不是密钥失效，只计数不累计连续失败——否则几轮下来唯一的 Key 会被降级，
        // 表现为「明明只有一个源却提示限流冷却」（2026-11-10 实际踩过）。
        db()->prepare('UPDATE source_keys SET fail_count = fail_count + 1, request_count = request_count + 1, last_used = NOW() WHERE id = ?')->execute([$keyId]);
    } else {
        db()->prepare('UPDATE source_keys SET fail_count = fail_count + 1, request_count = request_count + 1, consecutive_fail = consecutive_fail + 1, last_used = NOW() WHERE id = ?')->execute([$keyId]);
    }
}

/**
 * Unix 时间戳（浮点秒）→ DATETIME(3) 字符串（毫秒精度，服务器时区）。
 * 用整数微秒换算避免浮点误差；三时间点 recv_at/sent_at/resp_at 统一走这里，
 * 保证与 PHP date() 默认时区一致、可与其他 DATETIME 列直接比较。
 */
function ts_datetime3(float $ts): string
{
    $us = (int)round($ts * 1000000);
    $sec = intdiv($us, 1000000);
    $ms = intdiv($us - $sec * 1000000, 1000);
    return date('Y-m-d H:i:s', $sec) . sprintf('.%03d', $ms);
}

/**
 * 记录日志 + 更新源计数（含 token 统计：输入/输出/命中缓存）。
 *
 * 用关联数组传参：字段近 20 个且多为可选，位置参数极易错位（尤其 body / error_body
 * 这两个大文本，一旦串位会把请求体当错误体存进去，事后无法从日志分辨）。
 * 键名与 request_logs 列名保持一致，便于对照。
 *
 * 常用键：
 *   client / source / source_key  记录对象（null=未关联）
 *   model / stream / success       基本信息
 *   http / ms / ttft_ms            状态码、上游耗时、首字节延迟（-1=非流式）
 *   chars / error / tokens         字符数、错误、token 统计
 *   body / error_body              请求体 JSON、上游错误体（大文本，会压缩落盘）
 *   requested_at                   秒级时间（历史字段）
 *   recv_ts / sent_ts / resp_ts    接收 / 发送上游 / 上游返回（Unix 浮点秒）
 */
function log_request(array $p): void
{
    $client      = $p['client'] ?? null;
    $source      = $p['source'] ?? null;
    $sourceKey   = $p['source_key'] ?? null;
    $model       = (string)($p['model'] ?? '');
    $stream      = (bool)($p['stream'] ?? false);
    $success     = (bool)($p['success'] ?? false);
    $http        = (int)($p['http'] ?? 0);
    $ms          = (int)($p['ms'] ?? 0);
    $ttftMs      = (int)($p['ttft_ms'] ?? -1);
    $chars       = (int)($p['chars'] ?? 0);
    $error       = (string)($p['error'] ?? '');
    $tokens      = is_array($p['tokens'] ?? null) ? $p['tokens'] : [];
    $body        = isset($p['body']) && $p['body'] !== null ? (string)$p['body'] : null;
    $requestedAt = isset($p['requested_at']) && $p['requested_at'] !== null ? (string)$p['requested_at'] : null;
    $errorBody   = isset($p['error_body']) && $p['error_body'] !== null ? (string)$p['error_body'] : null;
    $recvTs      = $p['recv_ts'] ?? null;
    $sentTs      = $p['sent_ts'] ?? null;
    $respTs      = $p['resp_ts'] ?? null;
    // 载荷记录（settings.payload_log，默认关）：关闭时既不落盘也不写库正文，
    // 后台「查看请求」按钮随之隐藏（has_payload=0），省磁盘与压缩开销。
    // 开启时保证「不截断」：优先完整落盘（文件无大小上限）；落盘失败降级写库，
    // 单段超 2MB 自动分段进 request_payload_parts（payload_db_fallback），
    // 绝不再用旧的 65535 截断——那会切掉 JSON 尾部的 thinking/temperature 等参数。
    $payloadPath = null;
    $dbBody = null;
    $dbErrorBody = null;
    $parts = [];
    if (!payload_log_enabled() && $errorBody !== null) {
        // 载荷记录关闭时也要保留一小段上游错误：429/400 的排查几乎全靠它
        // （如日日新的 {"error":{"message":"rpm exhausted",...}}），限长避免占用空间。
        $dbErrorBody = mb_strcut((string)$errorBody, 0, 1000, 'UTF-8');
        // 4xx（尤其 400 InvalidParameter）额外保留请求体开头：上游说「请求非法」时，
        // 只看错误体无法定位是哪段消息有问题。空串本身也是证据（编码失败会发出空 body）。
        if ($body !== null && $http >= 400 && $http < 500) {
            $dbBody = mb_strcut((string)$body, 0, 65536, 'UTF-8');
        }
    }
    if (payload_log_enabled() && ($body !== null || $errorBody !== null)) {
        $w = payload_write($body, $errorBody);
        if ($w['path'] !== null) {
            $payloadPath = $w['path'];
            payload_alert_clear();   // 落盘恢复 → 自动清除降级告警（无降级时仅一次主键查询）
        } else {
            payload_alert_mark((string)($w['error'] ?? '未知原因'));
            [$dbBody, $dbErrorBody, $parts] = payload_db_fallback($body, $errorBody);
        }
    }
    $row = [
        'client_key_id'     => $client ? (int)$client['id'] : null,
        'source_id'         => $source ? (int)$source['id'] : null,
        'source_key_id'     => $sourceKey ? (int)$sourceKey['id'] : null,
        'source_key_note'   => $sourceKey ? mb_substr((string)($sourceKey['note'] ?? ''), 0, 100, 'UTF-8') : '',
        'model'             => mb_substr($model, 0, 100, 'UTF-8'),
        'stream'            => $stream ? 1 : 0,
        'status'            => $success ? 1 : 0,
        'status_code'       => $http,
        'response_ms'       => $ms,
        'ttft_ms'           => $ttftMs,
        'prompt_chars'      => $chars,
        'error_message'     => mb_substr($error, 0, 500, 'UTF-8'),
        'prompt_tokens'     => (int)($tokens['prompt'] ?? 0),
        'completion_tokens' => (int)($tokens['completion'] ?? 0),
        'cached_tokens'     => (int)($tokens['cached'] ?? 0),
        'request_body'      => $dbBody,
        'upstream_error'    => $dbErrorBody,
        'payload_path'      => $payloadPath,
        'requested_at'      => $requestedAt !== null ? $requestedAt : date('Y-m-d H:i:s'),
        'recv_at'           => $recvTs !== null ? ts_datetime3($recvTs) : null,
        'sent_at'           => $sentTs !== null ? ts_datetime3($sentTs) : null,
        'resp_at'           => $respTs !== null ? ts_datetime3($respTs) : null,
    ];
    // 质量诊断列（P1，docs/MODEL_QUALITY_GUARD_DESIGN.md 12.1）：同一个 INSERT 一并写，
    // 不额外增加任何查询；开关关闭时该数组为空，落库语句与改造前完全一致。
    $row += log_request_quality_fields($p['quality'] ?? []);
    $cols = array_keys($row);
    $marks = implode(', ', array_fill(0, count($cols), '?'));
    db()->prepare('INSERT INTO request_logs (' . implode(', ', $cols) . ') VALUES (' . $marks . ')')
        ->execute(array_values($row));
    // 超长载荷分段写库（仅落盘失败且单段超 2MB 时非空；不截断）
    if ($parts !== []) {
        payload_parts_write((int)db()->lastInsertId(), $parts);
    }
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
