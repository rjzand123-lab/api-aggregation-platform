<?php
/**
 * install 目录来源 IP 白名单守卫（内网专用）
 * 仅允许局域网私网段 192.168.0.0/16 访问安装向导；
 * 公网 IP、其他私网段与回环 127.0.0.1（CF 内网穿透转发的来源）一律 403。
 * 逻辑放在项目代码内，不依赖 nginx 配置；被 install 各 PHP 入口 require。
 */
declare(strict_types=1);

/** 来源 IP 是否属于内网私网段（192.168.0.0/16） */
function install_is_lan(string $ip): bool
{
    $n = ip2long(trim($ip));
    if ($n === false) {
        return false;
    }
    $n &= 0xFFFFFFFF;
    // 仅放行 192.168.0.0/16
    foreach (['192.168.0.0/16'] as $cidr) {
        [$net, $bits] = explode('/', $cidr);
        $mask = (0xFFFFFFFF << (32 - (int)$bits)) & 0xFFFFFFFF;
        if (($n & $mask) === (ip2long($net) & $mask)) {
            return true;
        }
    }
    return false;
}

if (!install_is_lan((string)($_SERVER['REMOTE_ADDR'] ?? ''))) {
    http_response_code(403);
    header('Content-Type: text/html; charset=utf-8');
    echo '403 Forbidden：安装向导仅允许局域网内访问。';
    exit;
}
