<?php
/**
 * WorkBuddy 档位探测的判定辅助：随机哨兵、响应接受判定、effort 拒绝判定
 * 由 common/workbuddy-probe-effort.php 加载；实际扫描逻辑仍在主文件。
 */
declare(strict_types=1);

/** 随机哨兵：绝不可能是合法档位值，且每次不同 */
function workbuddy_probe_sentinel(): string
{
    return 'probe_sentinel_' . bin2hex(random_bytes(12));
}

/**
 * 判定一次探测响应是否算「被接受」。
 *
 * Trae/WorkBuddy 这类私有网关常以 HTTP 200 + 错误体回失败，
 * 所以不能只看 http 码：2xx 且响应体不像错误信封才算接受。
 */
function workbuddy_probe_accepted(int $http, string $body): bool
{
    if ($http < 200 || $http >= 300) {
        return false;
    }
    $head = trim(substr($body, 0, 200));
    // 空 body（流式被中断等）不算明确接受
    if ($head === '') {
        return false;
    }
    // 明显的错误信封（HTTP 200 但 code != 0）
    if (preg_match('/^\s*\{/', $head) === 1) {
        $j = json_decode(substr($body, 0, 4000), true);
        if (is_array($j) && isset($j['code']) && (int)$j['code'] !== 0) {
            return false;
        }
    }
    // SSE 正常会有 data: 行
    return str_contains($body, 'data:') || str_contains($body, '"choices"') || str_contains($body, '"delta"');
}

/**
 * 判定一次拒绝是否「因为 effort 字段非法」。
 *
 * 只有确证是「字段/取值不被接受」才继续扫描；因限流、余额、鉴权失败而拒绝的，
 * 一律 unknown —— 否则会把 429 当成「这个档位不支持」，结论全错。
 */
function workbuddy_probe_is_effort_rejection(int $http, string $body): bool
{
    if ($http === 429 || $http === 401 || $http === 403) {
        return false;
    }
    $lower = strtolower($body);
    foreach (['reasoning_effort', 'reasoning effort', 'invalid effort', 'unsupported effort',
              'invalid parameter', 'unrecognized', 'unknown field', 'invalid_argument',
              'invalid value', 'not supported'] as $needle) {
        if (str_contains($lower, $needle)) {
            return true;
        }
    }
    // 上游对非法字段常用 400
    return $http === 400;
}
