<?php
/**
 * mihomo 代理控制脚本（集成到项目目录，重装后重新运行即可）
 * 用法: php proxy/control.php <start|stop|status|update> [订阅链接]
 *   start   启动 mihomo（配置不存在时先用订阅链接生成）
 *   stop    停止 mihomo
 *   status  检查 mihomo 运行状态
 *   update  重新拉取订阅生成配置（需提供订阅链接）
 */
declare(strict_types=1);

$action = $argv[1] ?? 'status';
$subUrl = $argv[2] ?? '';

$dir = __DIR__;
$bin = $dir . '/mihomo';
$cfg = $dir . '/config.yaml';
$log = $dir . '/mihomo.log';
$pidFile = $dir . '/mihomo.pid';
$port = 7890;

function out(string $s): void { echo $s . "\n"; }

/**
 * 校验订阅链接：仅允许 http/https URL，且不含 shell 特殊字符。
 * 订阅链接会作为参数传给 gen-config.php（proc_open 数组形式，不经过 shell），
 * 此处再收紧一层，确保流入进程参数的值是纯 URL。
 */
function valid_sub_url(string $url): bool
{
    if ($url === '') {
        return false;
    }
    if (preg_match('/[;&|`$(){}<>*\[\]~!#\\\\\s]/', $url)) {
        return false;
    }
    $parts = parse_url($url);
    return in_array($parts['scheme'] ?? '', ['http', 'https'], true)
        && ($parts['host'] ?? '') !== '';
}

function is_running(): bool
{
    global $pidFile;
    if (is_file($pidFile)) {
        $pid = (int)trim((string)@file_get_contents($pidFile));
        if ($pid > 0 && @posix_kill($pid, 0)) {
            return true;
        }
    }
    // 兜底：检查端口
    $conn = @fsockopen('127.0.0.1', 7890, $errno, $errstr, 1);
    if ($conn) { fclose($conn); return true; }
    return false;
}

function gen_config(string $subUrl): bool
{
    global $dir, $cfg;
    if (!valid_sub_url($subUrl)) {
        out('订阅链接不合法（仅支持 http/https URL）');
        return false;
    }
    // 订阅链接先写入 sub_url.txt，再无参数调用 gen-config.php 从文件读取。
    // proc_open 参数为固定路径字面量（php + gen-config.php），不含任何用户输入。
    $subFile = $dir . '/sub_url.txt';
    if (@file_put_contents($subFile, $subUrl) === false) {
        out('写入订阅链接失败: ' . $subFile);
        return false;
    }
    $outArr = [];
    $code = 1;
    $p = proc_open([PHP_BINARY, $dir . '/gen-config.php'], [1 => ['pipe', 'w']], $pipes);
    if (is_resource($p)) {
        $outArr = explode("\n", trim((string)stream_get_contents($pipes[1])));
        fclose($pipes[1]);
        $code = proc_close($p);
    }
    if ($code !== 0) {
        out('配置生成失败: ' . implode("\n", $outArr));
        return false;
    }
    return is_file($cfg);
}

switch ($action) {
    case 'start':
        if (!is_file($bin)) { out('mihomo 二进制不存在: ' . $bin); exit(1); }
        if (!is_file($cfg)) {
            if ($subUrl === '') { out('配置不存在且未提供订阅链接，无法启动'); exit(1); }
            if (!gen_config($subUrl)) { exit(1); }
        }
        if (is_running()) { out('mihomo 已在运行'); exit(0); }
        // 启动 mihomo（参数为固定路径字面量，不经过 shell），捕获 PID 写入 pidFile
        $p = proc_open([$bin, '-d', $dir, '-f', $cfg], [1 => ['file', $log, 'a'], 2 => ['file', $log, 'a']], $pipes);
        $pid = 0;
        if (is_resource($p)) {
            $status = proc_get_status($p);
            $pid = (int)($status['pid'] ?? 0);
        }
        if ($pid > 0) {
            @file_put_contents($pidFile, (string)$pid);
        }
        // 等待端口就绪
        for ($i = 0; $i < 20; $i++) {
            usleep(300000);
            if (is_running()) { out('mihomo 已启动，代理端口 127.0.0.1:' . $port); exit(0); }
        }
        out('mihomo 启动超时，请查看日志: ' . $log);
        exit(1);

    case 'stop':
        if (is_file($pidFile)) {
            $pid = (int)trim((string)@file_get_contents($pidFile));
            if ($pid > 0) { @posix_kill($pid, 15); }
            @unlink($pidFile);
        }
        // 兜底：pkill
        exec('pkill -f "mihomo -d" 2>/dev/null');
        sleep(1);
        out(is_running() ? 'mihomo 停止失败' : 'mihomo 已停止');
        exit(0);

    case 'status':
        out(is_running() ? 'running' : 'stopped');
        exit(0);

    case 'update':
        if ($subUrl === '') { out('请提供订阅链接'); exit(1); }
        if (is_running()) {
            exec('pkill -f "mihomo -d" 2>/dev/null');
            sleep(1);
        }
        if (!gen_config($subUrl)) { exit(1); }
        out('配置已更新，请运行 start 启动');
        exit(0);

    default:
        out("用法: php proxy/control.php <start|stop|status|update> [订阅链接]");
        exit(1);
}