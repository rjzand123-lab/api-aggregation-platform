<?php
/**
 * 统一调试开关 + 错误收集与日志（横切基础设施 · 基础层）
 *
 * 职责：判定 DEBUG、收集错误、写日志。钩子注册与浮层呈现见 debug-hooks.php。
 *
 * 为什么 API 路径不开输出缓冲：本网关的 SSE 靠 echo + flush 逐块下发，而
 * stream_flush() 只调用一次 ob_flush()（仅冲刷最内层缓冲）。若在外层再加一层
 * 缓冲，数据会滞留，流式首字被整段响应时长卡住。因此缓冲与浮层只对 HTML 页面
 * 启用，API 一律走日志。
 *
 * 开关来源（config.php 保持静态单一来源，且不放开其写权限）：
 *   common/config.php 的 'debug' => false 为默认值；
 *   后台「系统设置」的开关写 runtime/debug.on 标记文件作为运行时覆盖。
 *   任一为真即 DEBUG=true。config.php 为 root:root、www 不可写，这是有意的
 *   安全姿态，后台开关因此不复写配置文件。
 *
 * 关联：common/bootstrap.php（加载本文件并调用 debug_boot）、debug-hooks.php
 *       （钩子与浮层）、api/admin-routes/settings.php（开关读写）。
 */
declare(strict_types=1);

const DEBUG_FLAG_FILE = __DIR__ . '/../runtime/debug.on';
const DEBUG_LOG_FILE  = __DIR__ . '/../runtime/debug.log';
/** 单请求最多收集的错误条数，防止异常风暴把内存打爆 */
const DEBUG_MAX_ERRORS = 50;

/** DEBUG 是否生效：运行时开关文件优先，其次 config.php 的静态默认 */
function debug_enabled(): bool
{
    if (is_file(DEBUG_FLAG_FILE)) {
        return true;
    }
    return (bool)($GLOBALS['config']['debug'] ?? false);
}

/** config.php 里的静态默认值（后台展示「配置文件默认」用） */
function debug_config_default(): bool
{
    return (bool)($GLOBALS['config']['debug'] ?? false);
}

/**
 * 当前请求是否 HTML 页面形态。
 * API（/v1/、/api/）与 CLI 返回 false —— 它们不能注入 HTML，也不能加缓冲层。
 */
function debug_is_page(): bool
{
    if (PHP_SAPI === 'cli') {
        return false;
    }
    $script = (string)($_SERVER['SCRIPT_NAME'] ?? '');
    foreach (['/v1/', '/api/'] as $apiPrefix) {
        if (str_starts_with($script, $apiPrefix)) {
            return false;
        }
    }
    return true;
}

/** 收集一条错误（上限保护）。日志交由 PHP 自身 error_log 或 debug_emit 处理 */
function debug_collect(string $level, string $msg, string $file, int $line, string $trace = ''): void
{
    $errors = &$GLOBALS['debug_errors'];
    if (!is_array($errors)) {
        $errors = [];
    }
    if (count($errors) >= DEBUG_MAX_ERRORS) {
        return;
    }
    $errors[] = [
        'level' => $level,
        'msg'   => $msg,
        'file'  => $file,
        'line'  => $line,
        'trace' => $trace,
    ];
}

/** 写日志：DEBUG 时追加到 runtime/debug.log，同时始终进 PHP error_log */
function debug_emit(string $line): void
{
    $uri  = PHP_SAPI === 'cli' ? 'cli' : (string)($_SERVER['REQUEST_URI'] ?? '-');
    $text = '[' . date('Y-m-d H:i:s') . '] ' . $uri . ' | ' . $line;
    @error_log('[debug] ' . $text);
    if (DEBUG) {
        @file_put_contents(DEBUG_LOG_FILE, $text . PHP_EOL, FILE_APPEND | LOCK_EX);
    }
}

/** 收尾：只关本项目自开的缓冲；DEBUG 关闭时不重复写日志（PHP 已记） */
function debug_flush_buffer(array $errors): void
{
    if (($GLOBALS['debug_buffering'] ?? false) && ob_get_level() > 0) {
        ob_end_flush();
    }
    if (!DEBUG) {
        return;
    }
    foreach ($errors as $one) {
        debug_emit($one['level'] . ': ' . $one['msg'] . ' in ' . $one['file'] . ':' . $one['line']);
    }
}

// 钩子与呈现层：同属调试子系统，随基础层一起装载，保证错误在业务代码前被接管
require_once __DIR__ . '/debug-hooks.php';
