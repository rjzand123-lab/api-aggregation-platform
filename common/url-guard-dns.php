<?php
/**
 * URL 安全守卫的 DNS / IP 层：子进程能力探测、带超时域名解析、内网网段判定
 * 由 common/url-guard.php 加载；供 url_host_is_private() 与 url_guard_error() 使用。
 */
declare(strict_types=1);

/**
 * 当前 SAPIs 是否具备启动子进程的能力。
 *
 * PHP-FPM 出于安全通常在 php.ini 的 disable_functions 里禁掉
 * exec/system/passthru/popen/proc_open；CLI 下这些可用。
 * 这个差别会让「同一段代码 CLI 测得通、线上 500」，必须显式判断。
 */
function url_can_spawn(): bool
{
    static $ok = null;
    if ($ok !== null) {
        return $ok;
    }
    // 必须精确检查**本文件真正要调用的那一个函数** proc_open。
    // 不能"任一子进程函数可用即放行"：本项目 php.ini 禁了 exec/system/popen/proc_open，
    // 但漏掉了 shell_exec —— 按集合判断会误判为可用，随后调用 proc_open 直接 Fatal。
    $disabled = array_map('trim', explode(',', (string)ini_get('disable_functions')));
    return $ok = function_exists('proc_open') && !in_array('proc_open', $disabled, true);
}

/**
 * 带硬超时的域名解析：返回该域名背后的 IP 列表（查不到返回空数组）。
 *
 * 用 `timeout <秒> getent ahosts <域名>` 而不是 PHP 原生 DNS 函数，
 * 因为原生函数没有超时参数，遇到黑洞域名会阻塞数十秒拖垮 PHP-FPM。
 * 命令不可用或超时一律返回空数组（调用方按「无法证明是内网」放行）。
 *
 * @return string[]
 */
function url_resolve_hosts(string $host): array
{
    // 只接受合法域名字符，避免把奇怪输入拼进命令行
    if (!preg_match('/^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$/i', $host)) {
        return [];
    }
    // 生产 PHP-FPM 常禁用 proc_open/exec（本项目 php.ini 即如此）：
    // 没有子进程能力时**直接放弃解析层**，绝不退回 dns_get_record ——
    // 那个函数没有超时参数，遇到黑洞域名会把 FPM worker 卡住数十秒，
    // 用户填一个不存在的域名就能拖垮整站（比 SSRF 本身更严重的可用性事故）。
    // 此时仅靠字面量层 + 危险域名黑名单把关，残留风险已在文件头记录。
    if (!url_can_spawn()) {
        return [];
    }
    $cmd = ['timeout', '2', 'getent', 'ahosts', $host];
    $spec = [0 => ['pipe', 'r'], 1 => ['pipe', 'w'], 2 => ['pipe', 'w']];
    $proc = @proc_open($cmd, $spec, $pipes);
    if (!is_resource($proc)) {
        return [];
    }
    fclose($pipes[0]);
    $out = (string)stream_get_contents($pipes[1]);
    fclose($pipes[1]);
    fclose($pipes[2]);
    proc_close($proc);

    $ips = [];
    foreach (preg_split('/\R/', $out) ?: [] as $line) {
        $fields = preg_split('/\s+/', trim($line)) ?: [];
        // getent ahosts 输出：<IP> <类型> <主机名>
        if ($fields !== [] && filter_var($fields[0], FILTER_VALIDATE_IP)) {
            $ips[$fields[0]] = true;
        }
    }
    return array_keys($ips);
}

/**
 * 单个 IP 是否属于内网 / 保留 / 不可路由网段。
 *
 * 用 PHP 内置 FILTER_FLAG_NO_PRIV_RANGE | FILTER_FLAG_NO_RES_RANGE 判定，
 * 它已覆盖 10/8、172.16/12、192.168/16、127/8、169.254/16、0/8、以及
 * IPv6 的 ::1、fc00::/7、fe80::/10 等。
 */
function url_ip_is_private(string $ip): bool
{
    $public = filter_var(
        $ip,
        FILTER_VALIDATE_IP,
        FILTER_FLAG_NO_PRIV_RANGE | FILTER_FLAG_NO_RES_RANGE
    );
    return $public === false;
}
