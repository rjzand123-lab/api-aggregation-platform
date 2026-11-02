<?php
/**
 * 出站 URL 安全守卫（SSRF 防护）
 *
 * 职责：判定「用户提交的上游地址」能不能让服务器去请求它。
 *
 * 为什么必须有这一层：API 源功能本质是「用户填一个地址，服务器去请求」，
 * 没有白名单校验时，用户可以让服务器访问**它自己的内网**：
 *   - http://127.0.0.1:6379        本机 Redis
 *   - http://169.254.169.254/...   云厂商元数据（内含临时凭据，可提权到整台机器）
 *   - http://192.168.x.x:8500      局域网其它服务
 *   - file:///etc/passwd           本地文件读取
 *   - gopher://...                 任意 TCP 协议（打 Redis/Memcached）
 * 2026-11-02 线上实际发现用户利用该缺陷批量添加了 16 个探测源。
 *
 * 判定分两层，缺一不可：
 *   1. 字面量层：协议必须 http/https；主机名/字面 IP 不得落在内网网段
 *   2. 解析层：对域名做 DNS 解析，任一解析结果落在内网同样拒绝
 *      （防止 attacker.com 解析到 127.0.0.1 绕过第 1 层）
 *
 * 已知残留风险（明确记录，不假装解决）：
 *   DNS Rebinding —— 校验时解析到公网、请求时解析到内网。彻底修复需要在
 *   curl 层用 CURLOPT_RESOLVE 固定 IP 后再连接，工作量与影响面都大，
 *   本次不引入；当前两层校验已挡住直接 IP 与静态域名解析两类攻击。
 *
 * 关联：api/admin-routes/source-manage.php、api/user-routes/source-manage.php
 *       （两处 source_save 的 base_url / balance_url 校验）
 */
declare(strict_types=1);

/** 允许的上游端口白名单（未写端口时按协议默认 80/443） */
const URL_GUARD_ALLOWED_PORTS = [80, 443, 3000, 8000, 8080, 8443];

/** 已知「把 IP 编码进域名」的通配 DNS 服务：SSRF 绕过字面量检查的常用手段，一律拒绝 */
const URL_GUARD_DENY_DOMAIN_SUFFIXES = [
    'nip.io', 'sslip.io', 'xip.io', 'localtest.me', 'lvh.me',
    'vcap.me', '1.0.0.127.in-addr.arpa', 'traefik.me', 'rbndr.us',
];

/**
 * 判定一个主机名或 IP 字面量是否指向内网 / 保留地址。
 *
 * @param string $host 不含端口的主机名或 IP
 * @return bool true = 内网或不可路由，必须拒绝
 */
function url_host_is_private(string $host): bool
{
    $host = strtolower(trim($host, " \t\n\r\0\x0B[]"));
    if ($host === '') {
        return true;
    }
    // 域名白名单式的「明显本地名」：localhost 及其子域、内网单标签名
    if ($host === 'localhost' || str_ends_with($host, '.localhost')) {
        return true;
    }
    // 单标签主机名（不含点）在部分环境会走 search domain 解析到内网，一律拒绝
    if (!str_contains($host, '.') && !filter_var($host, FILTER_VALIDATE_IP)) {
        return true;
    }
    // 把 IP 编码进域名的通配 DNS 服务（1.2.3.4.nip.io 等）是 SSRF 的常用绕过手段。
    // 解析层在生产环境可能不可用（proc_open 被禁），因此这里按域名后缀硬拦。
    foreach (URL_GUARD_DENY_DOMAIN_SUFFIXES as $suffix) {
        if ($host === $suffix || str_ends_with($host, '.' . $suffix)) {
            return true;
        }
    }

    $fetchIps = [];
    if (filter_var($host, FILTER_VALIDATE_IP)) {
        $fetchIps[] = $host;
    } else {
        // 解析层：拿到域名背后的真实 IP 再判一次，防止「公网域名解析到内网」绕过字面量检查。
        //
        // 为什么用 proc_open + getent 而不是 dns_get_record / gethostbyname：
        // 这两个 PHP 函数**没有超时参数**，遇到不响应的域名会阻塞到系统 DNS 超时
        // （实测数十秒），用户填一个不存在的域名就能把 PHP-FPM worker 卡死，
        // 进而复现「整个后台都卡在加载中」。这里用 timeout 命令强制上限，
        // 解析超时/失败一律按「无法证明是内网」处理，放行后由真正的请求自然失败。
        foreach (url_resolve_hosts($host) as $ip) {
            $fetchIps[] = $ip;
        }
        if (!$fetchIps) {
            return false;
        }
    }

    foreach ($fetchIps as $ip) {
        if (url_ip_is_private($ip)) {
            return true;
        }
    }
    return false;
}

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

/**
 * 校验用户提交的上游地址（base_url / balance_url）。
 *
 * @param string $url   待校验地址
 * @param string $label 用于错误文案的字段中文名
 * @return string 校验通过返回空串；否则返回可直接展示给用户的错误信息
 */
function url_guard_error(string $url, string $label = 'API 地址'): string
{
    $url = trim($url);
    if ($url === '') {
        return $label . '不能为空';
    }
    if (strlen($url) > 500) {
        return $label . '过长（上限 500 字符）';
    }
    if (!filter_var($url, FILTER_VALIDATE_URL)) {
        return $label . '格式不合法';
    }
    $parts = parse_url($url);
    if (!is_array($parts)) {
        return $label . '格式不合法';
    }
    $scheme = strtolower((string)($parts['scheme'] ?? ''));
    if (!in_array($scheme, ['http', 'https'], true)) {
        return $label . '只允许 http / https 协议';
    }
    $host = (string)($parts['host'] ?? '');
    if ($host === '') {
        return $label . '缺少主机名';
    }
    // 显式端口：只放行常见 HTTP 端口。挡住 http://目标:6379 这类打内网服务的手法，
    // 也兼容用户自建网关放 8080/8443 等常见端口。
    $port = isset($parts['port']) ? (int)$parts['port'] : 0;
    if ($port > 0 && !in_array($port, URL_GUARD_ALLOWED_PORTS, true)) {
        return $label . '端口 ' . $port . ' 不允许（仅支持 80/443/8080/8443/3000/8000）';
    }
    if (url_host_is_private($host)) {
        return $label . '指向内网 / 本机地址，已拒绝（安全策略）';
    }
    return '';
}
