<?php
/**
 * 客户端真实 IP 解析（CDN / 反向代理场景）
 *
 * 问题：套了 CDN 后源站看到的 REMOTE_ADDR 是 CDN 边缘节点地址，所有用户会挤成同一个 IP，
 * 按 IP 限速/审计就全部失效（"全是内网地址"）。本文件按后台配置从 CDN 透传头取真实客户端 IP。
 *
 * 信任边界（防伪造，必须遵守）：
 *   - 只有 REMOTE_ADDR 落在受信 CDN/代理网段内，才采信透传头；
 *   - 否则一律用 REMOTE_ADDR，避免攻击者直连源站伪造 X-Forwarded-For 绕过 IP 限速；
 *   - 后台可填 cdn_trusted_cidrs（逗号分隔 IP/CIDR），或 cdn_trust_all=1 信任任意来源（不推荐）。
 *
 * 配置（settings 表，后台可改，无需迁移）：
 *   cdn_mode          off(默认) | cloudflare | proxy
 *   cdn_trusted_cidrs 自定义受信网段，逗号分隔；cloudflare 模式为空时用内置 CF 网段
 *   cdn_ip_header     proxy 模式读取的头，默认 x-forwarded-for
 *   cdn_trust_all     1=不校验来源网段（仅限全站强制走同一 CDN 且有其他防护时使用）
 */
declare(strict_types=1);

/** Cloudflare 官方公开网段（2026 版），用于 cloudflare 模式下校验来源 */
function cdn_cloudflare_cidrs(): array
{
    return [
        '173.245.48.0/20', '103.21.244.0/22', '103.22.200.0/22', '103.31.4.0/22',
        '141.101.64.0/18', '108.162.192.0/18', '190.93.240.0/20', '188.114.96.0/20',
        '197.234.240.0/22', '198.41.128.0/17', '162.158.0.0/15', '104.16.0.0/13',
        '104.24.0.0/14', '172.64.0.0/13', '131.0.72.0/22',
        '2400:cb00::/32', '2606:4700::/32', '2803:f800::/32', '2405:b500::/32',
        '2405:8100::/32', '2a06:98c0::/29', '2c0f:f248::/32',
    ];
}

/** 规范化单个 IP（去端口、校验），非法返回空串 */
function ip_normalize(string $ip): string
{
    $ip = trim($ip);
    if ($ip === '') {
        return '';
    }
    // XFF 里可能带端口：1.2.3.4:5678 / [2001:db8::1]:443
    if ($ip[0] === '[') {
        $end = strpos($ip, ']');
        if ($end !== false) {
            $ip = substr($ip, 1, $end - 1);
        }
    } elseif (substr_count($ip, ':') === 1) {
        $ip = explode(':', $ip, 2)[0];
    }
    return filter_var($ip, FILTER_VALIDATE_IP) ? $ip : '';
}

/** 判断 IP 是否落在 CIDR 内（IPv4/IPv6 通用，纯二进制比较） */
function ip_in_cidr(string $ip, string $cidr): bool
{
    $cidr = trim($cidr);
    if ($cidr === '') {
        return false;
    }
    if (strpos($cidr, '/') === false) {
        return ip_normalize($ip) === ip_normalize($cidr) && ip_normalize($cidr) !== '';
    }
    [$net, $bits] = explode('/', $cidr, 2);
    $net = ip_normalize($net);
    $ip = ip_normalize($ip);
    if ($net === '' || $ip === '' || !ctype_digit($bits)) {
        return false;
    }
    $netBin = inet_pton($net);
    $ipBin = inet_pton($ip);
    if ($netBin === false || $ipBin === false || strlen($netBin) !== strlen($ipBin)) {
        return false;
    }
    $bits = (int)$bits;
    if ($bits < 0 || $bits > strlen($netBin) * 8) {
        return false;
    }
    $bytes = intdiv($bits, 8);
    $rem = $bits % 8;
    if ($bytes > 0 && substr($ipBin, 0, $bytes) !== substr($netBin, 0, $bytes)) {
        return false;
    }
    if ($rem > 0) {
        $mask = 0xFF << (8 - $rem) & 0xFF;
        if ((ord($ipBin[$bytes]) & $mask) !== (ord($netBin[$bytes]) & $mask)) {
            return false;
        }
    }
    return true;
}

/** 来源 IP 是否属于受信 CDN/代理（决定是否采信透传头） */
function cdn_source_trusted(string $remote, string $mode): bool
{
    if (function_exists('setting_get') && setting_get('cdn_trust_all', '0') === '1') {
        return true;
    }
    $custom = function_exists('setting_get') ? trim(setting_get('cdn_trusted_cidrs', '')) : '';
    $list = $custom !== ''
        ? array_filter(array_map('trim', explode(',', $custom)))
        : ($mode === 'cloudflare' ? cdn_cloudflare_cidrs() : []);
    foreach ($list as $cidr) {
        if (ip_in_cidr($remote, (string)$cidr)) {
            return true;
        }
    }
    return false;
}

/**
 * 解析真实客户端 IP；无法判定时回退 REMOTE_ADDR（永不返回空，除非请求本身没有 REMOTE_ADDR）。
 * 供 client_ip() 调用，也可在需要区分"真实 IP / 直连 IP"的场景单独使用。
 */
function client_ip_resolve(): string
{
    $remote = ip_normalize((string)($_SERVER['REMOTE_ADDR'] ?? ''));
    if ($remote === '') {
        return (string)($_SERVER['REMOTE_ADDR'] ?? '');
    }
    $mode = function_exists('setting_get') ? strtolower(trim(setting_get('cdn_mode', 'off'))) : 'off';
    if ($mode !== 'cloudflare' && $mode !== 'proxy') {
        return $remote; // 未开 CDN 模式：只认直连地址
    }
    if (!cdn_source_trusted($remote, $mode)) {
        return $remote; // 直连源站/不可信来源：忽略透传头，防伪造
    }
    if ($mode === 'cloudflare') {
        // CF-Connecting-IP 是 Cloudflare 写入的权威客户端地址
        $cf = ip_normalize((string)($_SERVER['HTTP_CF_CONNECTING_IP'] ?? ''));
        if ($cf !== '') {
            return $cf;
        }
        // 部分托管/二次代理只透传 XFF：取最左一跳
        $xff = (string)($_SERVER['HTTP_X_FORWARDED_FOR'] ?? '');
        foreach (explode(',', $xff) as $part) {
            $ip = ip_normalize($part);
            if ($ip !== '') {
                return $ip;
            }
        }
        return $remote;
    }
    // proxy 模式：按配置头取第一个合法地址
    $header = strtolower(trim(function_exists('setting_get') ? setting_get('cdn_ip_header', 'x-forwarded-for') : 'x-forwarded-for'));
    $key = 'HTTP_' . strtoupper(str_replace('-', '_', $header));
    $raw = (string)($_SERVER[$key] ?? '');
    if ($raw === '' && isset($_SERVER['HTTP_X_REAL_IP'])) {
        $raw = (string)$_SERVER['HTTP_X_REAL_IP'];
    }
    foreach (explode(',', $raw) as $part) {
        $ip = ip_normalize($part);
        if ($ip !== '') {
            return $ip;
        }
    }
    return $remote;
}
