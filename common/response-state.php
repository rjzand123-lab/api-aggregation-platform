<?php
/**
 * 模块 E：响应完整性保障（五类状态判定）
 *
 * 对应设计：docs/MODEL_QUALITY_GUARD_DESIGN.md 第 9 章。
 *
 * 现状：只有 no_content 一个雏形（TTFT 未打点即判定零输出），日志里分不清
 * 「上游错误信封」「网关解析失败」「客户端断开」，排查全靠人工猜。
 *
 * 五类状态（9.1）：
 *   ok                       —— 正常结束且有内容
 *   empty_no_content         —— HTTP 2xx 但零字节发给客户端（可换号重试，现有行为）
 *   upstream_error_envelope  —— HTTP 2xx 但上游用错误信封（Trae 4026/4008 等）
 *   parse_failed             —— 上游有输出但网关解析失败（不重试，记录 + 明确报错）
 *   client_write_failed      —— 网关正常但客户端断开（立即停止，不重试）
 * 另有 9.1 未列但必须能区分的两类（否则「上游 500」会被误记成 parse_failed）：
 *   upstream_http_error      —— 上游返回 4xx/5xx
 *   transport_error          —— 连接失败/超时/传输中断（http=0 或 curl 错误）
 *
 * 开关：settings.response_integrity=0（默认）时**不落状态列**，判定逻辑本身也只在
 *   被调用时才算（调用点已在 response-handler 里），因此默认路径零额外开销。
 *   置 1 后五类状态写入 request_logs.response_state。
 *
 * 禁止项（9.2）与本模块无关，均属现有转发层行为，本次不做改动。
 *
 * 关联：v1/response-handler.php（调用点）、common/stream-frames.php（finish_reason/工具调用采集）、
 *       common/quality-record.php（落库）。
 */
declare(strict_types=1);

require_once __DIR__ . '/quality-config.php';
require_once __DIR__ . '/quality-record.php';

/** 状态常量（取值与 request_logs.response_state 的注释一致） */
const RESP_OK = 'ok';
const RESP_EMPTY = 'empty_no_content';
const RESP_ERR_ENVELOPE = 'upstream_error_envelope';
const RESP_PARSE_FAILED = 'parse_failed';
const RESP_CLIENT_ABORT = 'client_write_failed';
const RESP_HTTP_ERROR = 'upstream_http_error';
const RESP_TRANSPORT = 'transport_error';

/**
 * 判定并记录本次请求的响应状态。
 *
 * @param array $r       proxy 返回的 result（ok/http/body/error/no_content…）
 * @param bool  $stream  是否流式
 * @param string $upBody 上游原始响应体（非流式用于判断「有无输出」）
 * @return string 状态标签
 */
function response_state_classify(array $r, bool $stream, string $upBody = ''): string
{
    $http = (int)($r['http'] ?? 0);
    $ok = !empty($r['ok']);
    $state = RESP_OK;
    if ($ok) {
        // 成功但当次一个字节都没写给客户端（TTFT 未打点）→ 零输出
        if (!empty($r['no_content'])) {
            $state = RESP_EMPTY;
        }
    } elseif ($http === 0) {
        // 连接失败/超时/传输中断（含「上游传输中断」）→ 传输层问题，不是解析问题
        $state = RESP_TRANSPORT;
    } elseif ($http >= 200 && $http < 300) {
        // 2xx 但被判失败：上游用错误信封（Trae/Qoder/iFlow 的 200 + 业务错误码）
        $state = response_is_error_envelope($r, $upBody) ? RESP_ERR_ENVELOPE : RESP_PARSE_FAILED;
    } elseif ($http >= 400) {
        $state = RESP_HTTP_ERROR;
    }
    // 客户端主动断开时以客户端状态为准（9.1：网关正常但客户端断开，不重试）
    if ($state !== RESP_OK && $stream && function_exists('connection_aborted') && connection_aborted()) {
        $state = RESP_CLIENT_ABORT;
    }
    if (quality_flag('response_integrity')) {
        quality_record_state($state);
    }
    return $state;
}

/**
 * 是否「上游 2xx + 错误信封」。
 * 判据：上游正文/错误文本能解析出 error 结构，或命中已知的业务错误码字样。
 */
function response_is_error_envelope(array $r, string $upBody): bool
{
    $body = $upBody !== '' ? $upBody : (string)($r['body'] ?? '');
    $err = (string)($r['error'] ?? '');
    foreach ([$body, $err] as $text) {
        if ($text === '') {
            continue;
        }
        $j = json_decode($text, true);
        if (is_array($j) && isset($j['error'])) {
            return true;
        }
        // 已知的反代业务错误码：Trae 4026（上下文超限）/ 4008（配额用尽）等
        if (preg_match('/(^|[^0-9])(4026|4008|4011)([^0-9]|$)/', $text) === 1) {
            return true;
        }
    }
    return false;
}

/**
 * 从非流式响应体里补采 finish_reason 与工具调用个数（流式在 stream-frames 里采）。
 * 解析失败不抛异常：这只是诊断，不能让日志逻辑影响响应。
 */
function response_state_capture_meta(string $chatBodyJson): void
{
    if (!quality_log_enabled() || $chatBodyJson === '') {
        return;
    }
    $j = json_decode($chatBodyJson, true);
    if (!is_array($j)) {
        return;
    }
    $choice = $j['choices'][0] ?? null;
    if (is_array($choice)) {
        quality_record_finish(isset($choice['finish_reason']) && is_string($choice['finish_reason']) ? $choice['finish_reason'] : null);
        $tc = $choice['message']['tool_calls'] ?? null;
        if (is_array($tc)) {
            quality_record_tool_calls(count($tc));
        }
    }
    // usage 里的 cached_tokens 已有独立列，这里不重复采集
}