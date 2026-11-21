<?php
/**
 * 全局错误钩子与调试浮层入口（横切基础设施 · 拦截层）
 *
 * 职责：注册 set_error_handler / set_exception_handler / shutdown 钩子，决定
 * 错误落到哪里——HTML 页面注入浮层、API/CLI 写日志、生产环境静默。
 * 基础能力（DEBUG 判定、收集、写日志）见 debug.php。
 *
 * 关联：由 debug.php 末尾 require；浮层 HTML 由 debug-render.php 按需渲染。
 */
declare(strict_types=1);

/** 注册钩子并定义 DEBUG 常量；必须在 bootstrap 读完 config 后第一时间调用 */
function debug_boot(): void
{
    if (!defined('DEBUG')) {
        define('DEBUG', debug_enabled());
    }
    $GLOBALS['debug_errors']    = [];
    $GLOBALS['debug_buffering'] = false;
    $GLOBALS['debug_rendered']  = false;

    set_error_handler('debug_on_error');
    set_exception_handler('debug_on_exception');
    register_shutdown_function('debug_on_shutdown');

    // 只有 HTML 页面开缓冲（API 走日志，理由见 debug.php 文件头）
    if (DEBUG && debug_is_page()) {
        ob_start();
        $GLOBALS['debug_buffering'] = true;
    }
}

/** set_error_handler 回调：返回 false 让 PHP 继续按 display_errors=0 写 error_log */
function debug_on_error(int $errno, string $errstr, string $errfile = '', int $errline = 0): bool
{
    // 被 @ 抑制的错误不打扰用户，也不进浮层
    if (!(error_reporting() & $errno)) {
        return false;
    }
    $levels = [
        E_WARNING         => 'WARNING',
        E_NOTICE          => 'NOTICE',
        E_USER_WARNING    => 'USER_WARNING',
        E_USER_NOTICE     => 'USER_NOTICE',
        E_DEPRECATED      => 'DEPRECATED',
        E_USER_DEPRECATED => 'USER_DEPRECATED',
    ];
    debug_collect($levels[$errno] ?? ('E' . $errno), $errstr, $errfile, $errline);
    return false;
}

/** set_exception_handler 回调：未捕获异常兜底，绝不把路径抛给客户端 */
function debug_on_exception(Throwable $e): void
{
    debug_collect('EXCEPTION', $e->getMessage(), $e->getFile(), $e->getLine(), $e->getTraceAsString());
    // 注册了 set_exception_handler 后 PHP 自己不再记录未捕获异常：若不在这里写日志，
    // 调试关闭时线上 API 的 500 会「只有一句服务器内部错误、没有任何堆栈可查」。
    // 因此无论 DEBUG 是否开启都写一份到 error_log；客户端仍只收到收敛后的通用文案。
    debug_emit('uncaught exception: ' . $e->getMessage() . ' in ' . $e->getFile() . ':' . $e->getLine()
        . PHP_EOL . $e->getTraceAsString());

    if (!debug_is_page()) {
        if (!headers_sent()) {
            http_response_code(500);
            header('Content-Type: application/json; charset=utf-8');
            echo json_encode([
                'error' => ['message' => '服务器内部错误', 'type' => 'internal_server_error', 'code' => 500],
            ], JSON_UNESCAPED_UNICODE);
        }
        return;
    }
    debug_render_page(true);
}

/** register_shutdown_function 回调：捕获致命错误并决定呈现方式 */
function debug_on_shutdown(): void
{
    $last       = error_get_last();
    $fatalTypes = [E_ERROR, E_PARSE, E_CORE_ERROR, E_COMPILE_ERROR, E_USER_ERROR];
    $isFatal    = $last && in_array($last['type'], $fatalTypes, true);

    if ($isFatal) {
        debug_collect('FATAL', (string)$last['message'], (string)$last['file'], (int)$last['line']);
    }
    $errors = $GLOBALS['debug_errors'] ?? [];
    if (!is_array($errors)) {
        $errors = [];
    }
    // 异常处理器可能已渲染过浮层，避免重复注入
    if (($GLOBALS['debug_rendered'] ?? false) === true) {
        return;
    }
    // DEBUG 关闭：handler 返回 false 时 PHP 自身已写 error_log，不重复写
    if (!DEBUG) {
        debug_flush_buffer($errors);
        return;
    }
    if (debug_is_page()) {
        debug_render_page((bool)$isFatal);
        return;
    }
    if ($isFatal) {
        debug_emit('fatal: ' . $last['message'] . ' in ' . $last['file'] . ':' . $last['line']);
    }
    debug_flush_buffer($errors);
}

/** DEBUG 开启且为页面时，把收集到的错误注入页面末尾（每请求只渲染一次） */
function debug_render_page(bool $fatal): void
{
    if (($GLOBALS['debug_rendered'] ?? false) === true) {
        return;
    }
    $GLOBALS['debug_rendered'] = true;

    $errors = $GLOBALS['debug_errors'] ?? [];
    require_once __DIR__ . '/debug-render.php';

    if ($fatal && $errors === []) {
        $errors = [['level' => 'FATAL', 'msg' => '页面渲染中断', 'file' => '', 'line' => 0, 'trace' => '']];
    }
    $floater = ($errors !== []) ? debug_floater_html($errors) : '';

    if (($GLOBALS['debug_buffering'] ?? false) && ob_get_level() > 0) {
        $body = (string)ob_get_clean();
        echo $body . $floater;
        return;
    }
    echo $floater;
}
