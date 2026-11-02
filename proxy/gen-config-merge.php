<?php
/**
 * 多订阅合并：纯文本解析各订阅 YAML 的 proxies/proxy-groups，分组加前缀合并。
 * 拆分：gen-config-merge-helpers.php 辅助函数
 * 被 proxy/gen-config.php 在订阅数 ≥2 时调用。
 * 返回合并后的完整配置字符串；失败返回 null（错误已写入 STDERR）。
 */
declare(strict_types=1);

require_once __DIR__ . '/gen-config-merge-helpers.php';

/** 合并多个订阅，返回完整配置字符串；失败返回 null */
function merge_subs(array $subs): ?string
{
    $allProxies = [];
    $allGroups  = [];
    $aiRefs     = [];
    $rules      = [];

    foreach ($subs as $i => $subUrl) {
        $prefix = '订阅' . ($i + 1) . '-';
        $yaml = merge_fetch_sub($subUrl);
        if ($yaml === false) {
            fwrite(STDERR, "订阅拉取失败: {$subUrl}\n");
            return null;
        }
        if (preg_match('/^[A-Za-z0-9+\/=]+$/', trim($yaml)) && strpos($yaml, 'proxies:') === false) {
            $decoded = base64_decode($yaml, true);
            if ($decoded !== false) {
                $yaml = $decoded;
            }
        }
        if (strpos($yaml, 'proxies:') === false) {
            fwrite(STDERR, "订阅内容不含有效节点: {$subUrl}\n");
            return null;
        }

        // 收集该订阅的节点名与分组名（用于引用加前缀）
        $nodeNames = [];
        foreach (merge_extract_section($yaml, 'proxies') as $line) {
            $n = merge_extract_name($line);
            if ($n !== '') {
                $nodeNames[$n] = true;
            }
        }
        $groupNames = [];
        foreach (merge_extract_section($yaml, 'proxy-groups') as $line) {
            $n = merge_extract_name($line);
            if ($n !== '') {
                $groupNames[$n] = true;
            }
        }

        // 合并 proxies（去重）
        foreach (merge_extract_section($yaml, 'proxies') as $line) {
            $n = merge_extract_name($line);
            if ($n !== '' && !isset($allProxies[$n])) {
                $allProxies[$n] = $line;
            }
        }

        // 合并 proxy-groups：分组名加前缀，引用加前缀
        foreach (merge_extract_section($yaml, 'proxy-groups') as $line) {
            $gname = merge_extract_name($line);
            if ($gname === '') {
                continue;
            }
            $newName = $prefix . $gname;
            $line = preg_replace('/name:\s*[\'"]?' . preg_quote($gname, '/') . '/', 'name: ' . $newName, $line, 1);
            $refs = merge_extract_proxies($line);
            if ($refs) {
                $mapped = [];
                foreach ($refs as $r) {
                    if (isset($nodeNames[$r]) || isset($groupNames[$r])) {
                        $mapped[] = $prefix . $r;
                    } else {
                        $mapped[] = $r; // DIRECT/REJECT 等内置值不加前缀
                    }
                }
                $line = preg_replace('/proxies:\s*\[.*?\]/', 'proxies: [' . implode(', ', $mapped) . ']', $line, 1);
            }
            $allGroups[$newName] = $line;
            if ($gname === 'AI服务') {
                $aiRefs[] = $newName;
            }
        }

        // 合并 rules
        foreach (merge_extract_section($yaml, 'rules') as $line) {
            $rules[] = $line;
        }
    }

    // 生成总 AI服务 分组（引用所有订阅的 AI服务 分组 + DIRECT）
    $aiRefs[] = 'DIRECT';
    $aiGroup = '    - { name: AI服务, type: select, proxies: [' . implode(', ', array_unique($aiRefs)) . '] }';

    // 读取 TUN 模式配置（从 settings 表）
    $tunEnabled = false;
    $speedTestInterval = 86400; // 默认24小时
    $speedTestUrl = 'http://www.gstatic.com/generate_204'; // 默认
    
    if (db_has_table('settings')) {
        $stmt = db()->prepare('SELECT svalue FROM settings WHERE skey = ?');
        $stmt->execute(['proxy']);
        $val = $stmt->fetchColumn();
        if ($val !== false && $val !== null && $val !== '') {
            $proxyCfg = json_decode((string)$val, true);
            if (is_array($proxyCfg)) {
                $tunEnabled = !empty($proxyCfg['tun_enable']);
                if (isset($proxyCfg['speed_test_interval'])) {
                    $speedTestInterval = (int)$proxyCfg['speed_test_interval'];
                }
                if (isset($proxyCfg['speed_test_url']) && $proxyCfg['speed_test_url']) {
                    $speedTestUrl = $proxyCfg['speed_test_url'];
                }
            }
        }
    }

    $header = <<<YAML
mixed-port: 7890
allow-lan: false
bind-address: '127.0.0.1'
mode: rule
log-level: info
external-controller: '127.0.0.1:9091'
dns:
    enable: true
    ipv6: false
    default-nameserver: [223.5.5.5, 119.29.29.29, 114.114.114.114]
    enhanced-mode: fake-ip
    fake-ip-range: 198.18.0.1/16
    use-hosts: true
    respect-rules: true
    proxy-server-nameserver: [223.5.5.5, 119.29.29.29, 114.114.114.114]
    nameserver: [223.5.5.5, 119.29.29.29, 114.114.114.114]
    fallback: [1.1.1.1, 8.8.8.8]
    fallback-filter: { geoip: true, geoip-code: CN, geosite: [gfw], ipcidr: [240.0.0.0/4], domain: [+.google.com, +.facebook.com, +.youtube.com] }
YAML;

    // TUN 模式配置
    if ($tunEnabled) {
        $header .= <<<YAML

tun:
    enable: true
    stack: system
    dns-hijack:
        - any:53
    auto-route: true
    auto-detect-interface: true
    mtu: 9000
YAML;
    } else {
        $header .= "\ntun:\n    enable: false\n";
    }

    $header .= "\nproxies:\n";

    return $header . "\n" . implode("\n", $allProxies) . "\nproxy-groups:\n" . $aiGroup . "\n" . implode("\n", $allGroups) . "\nrules:\n" . implode("\n", $rules) . "\n";
}
