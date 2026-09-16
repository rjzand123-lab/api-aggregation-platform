<?php
/**
 * 生成 mihomo 配置（支持多个 Clash 订阅链接）。
 * 用法：php proxy/gen-config.php <订阅链接1> [订阅链接2] ...
 *      或：php proxy/gen-config.php <"链接1\n链接2">（换行分隔）
 * 单订阅：原样保存订阅 YAML（保留订阅商完整分组与 rules），仅做安全调整。
 * 多订阅：调用 gen-config-merge.php 纯文本解析合并，分组加前缀，生成总 AI服务 分组。
 */
declare(strict_types=1);

// CLI 独立运行：加载公共引导以提供 db_has_table()/db()（读取测速/TUN 配置）。
// 必须在引用任何 db 函数之前加载，否则 CLI 下直接 fatal（历史上订阅更新因此静默失败）。
require_once dirname(__DIR__) . '/common/bootstrap.php';

require_once __DIR__ . '/gen-config-merge.php';

// 收集订阅链接（参数 + 换行分隔；无参数时从 sub_url.txt 读取，供 control.php 安全调用）
$subs = [];
foreach (array_slice($argv, 1) as $arg) {
    foreach (preg_split('/[\r\n,]+/', $arg) ?: [] as $u) {
        $u = trim($u);
        if ($u !== '') {
            $subs[] = $u;
        }
    }
}
if (!$subs) {
    $subFile = __DIR__ . '/sub_url.txt';
    if (is_file($subFile)) {
        foreach (preg_split('/[\r\n,]+/', (string)@file_get_contents($subFile)) ?: [] as $u) {
            $u = trim($u);
            if ($u !== '') {
                $subs[] = $u;
            }
        }
    }
}
$subs = array_values(array_unique($subs));
if (!$subs) {
    fwrite(STDERR, "用法: php proxy/gen-config.php <订阅链接1> [订阅链接2] ...\n");
    exit(1);
}

// 校验每个订阅链接：仅允许 http/https，且拒绝内网/环回/私有地址（SSRF 防护）
foreach ($subs as $subUrl) {
    $parts = parse_url($subUrl);
    if (!in_array($parts['scheme'] ?? '', ['http', 'https'], true)) {
        fwrite(STDERR, "订阅链接仅支持 http/https: {$subUrl}\n");
        exit(1);
    }
    $host = strtolower((string)($parts['host'] ?? ''));
    $ip = gethostbyname($host);
    if (filter_var($ip, FILTER_VALIDATE_IP)) {
        if (filter_var($ip, FILTER_VALIDATE_IP, FILTER_FLAG_NO_PRIV_RANGE | FILTER_FLAG_NO_RES_RANGE) === false) {
            fwrite(STDERR, "订阅链接指向内网/私有地址，已拒绝: {$subUrl}\n");
            exit(1);
        }
    }
}

/** 安全调整：只监听本地，禁止局域网访问，确保 mixed-port 与 external-controller 端口统一（9091，PHP 侧 mihomo_api 固定连此端口） */
function secure_yaml(string $yaml): string
{
    $yaml = preg_replace('/^allow-lan:\s*.*$/m', 'allow-lan: false', $yaml);
    $yaml = preg_replace("/^bind-address:\s*.*$/m", "bind-address: '127.0.0.1'", $yaml);
    // 订阅商 YAML 自带 external-controller（如 9090 已被系统 Cockpit 占用），强制覆盖为 PHP 期望的 9091
    $yaml = preg_replace("/^external-controller:\s*.*$/m", "external-controller: '127.0.0.1:9091'", $yaml);
    if (strpos($yaml, 'mixed-port:') === false) {
        $yaml = "mixed-port: 7890\n" . $yaml;
    }
    
    // 读取测速配置并替换 url-test 和 fallback 分组的参数
    $speedTestInterval = 86400; // 默认24小时
    $speedTestUrl = 'http://www.gstatic.com/generate_204'; // 默认
    
    if (db_has_table('settings')) {
        try {
            $stmt = db()->prepare('SELECT svalue FROM settings WHERE skey = ?');
            $stmt->execute(['proxy']);
            $val = $stmt->fetchColumn();
            if ($val !== false && $val !== null && $val !== '') {
                $proxyCfg = json_decode((string)$val, true);
                if (is_array($proxyCfg)) {
                    if (isset($proxyCfg['speed_test_interval'])) {
                        $speedTestInterval = (int)$proxyCfg['speed_test_interval'];
                    }
                    if (isset($proxyCfg['speed_test_url']) && $proxyCfg['speed_test_url']) {
                        $speedTestUrl = $proxyCfg['speed_test_url'];
                    }
                }
            }
        } catch (\Throwable $e) {
            // CLI 环境可能没有 PDO，使用默认值
        }
    }
    
    // 替换 url-test / fallback 分组的 url 与 interval（兼容行内 { ... } 与多行两种 YAML 格式）：
    //  - 行内: { name: 自动选择, type: url-test, proxies: [...], url: 'http://...', interval: 86400 }
    //  - 多行: type: url-test\n    url: 'http://...'\n    interval: 86400
    // 正则分组：1=type..url前缀 2=url: 3=前引号 4=url值 5=后引号 6=中间分隔 7=interval: 8=旧间隔
    // 保留 $m[6]（行内是 ", "，多行是 "\n"），避免替换后粘连丢逗号导致 YAML 解析失败。
    $yaml = preg_replace_callback(
        '/(type:\s*(?:url-test|fallback).*?)(url:\s*)([\'"]?)([^\'",}\s]+)([\'"]?)(.*?)(interval:\s*)(\d+)/ms',
        function ($matches) use ($speedTestInterval, $speedTestUrl) {
            return $matches[1] . $matches[2] . $speedTestUrl . $matches[5] . $matches[6] . $matches[7] . $speedTestInterval;
        },
        $yaml
    );
    
    return $yaml;
}

$dir = __DIR__;
$file = $dir . '/config.yaml';

// ---------- 单订阅：原样保存订阅 YAML（保留订阅商完整分组与 rules） ----------
if (count($subs) === 1) {
    $yaml = merge_fetch_sub($subs[0]);
    if ($yaml === false) {
        fwrite(STDERR, "订阅拉取失败: {$subs[0]}\n");
        exit(1);
    }
    $yaml = secure_yaml($yaml);
    
    // 读取 TUN 模式配置并添加到 YAML
    $tunEnabled = false;
    if (db_has_table('settings')) {
        try {
            $stmt = db()->prepare('SELECT svalue FROM settings WHERE skey = ?');
            $stmt->execute(['proxy']);
            $val = $stmt->fetchColumn();
            if ($val !== false && $val !== null && $val !== '') {
                $proxyCfg = json_decode((string)$val, true);
                if (is_array($proxyCfg) && isset($proxyCfg['tun_enable'])) {
                    $tunEnabled = (bool)$proxyCfg['tun_enable'];
                }
            }
        } catch (\Throwable $e) {
            // CLI 环境可能没有 PDO，忽略
        }
    }
    
    // 添加 TUN 配置段
    if ($tunEnabled) {
        $yaml .= "\ntun:\n    enable: true\n    stack: system\n    dns-hijack:\n        - any:53\n    auto-route: true\n    auto-detect-interface: true\n    mtu: 9000\n";
    } else {
        $yaml .= "\ntun:\n    enable: false\n";
    }
    
    if (file_put_contents($file, $yaml) === false) {
        fwrite(STDERR, "写入 {$file} 失败\n");
        exit(1);
    }
    // 记录订阅更新时间（unix 时间戳），供后台 proxy_get 展示
    @file_put_contents($dir . '/sub_updated.txt', (string)time());
    echo "配置已生成: {$file}（单订阅，保留订阅商分组" . ($tunEnabled ? '，TUN已启用' : '') . "）\n";
    exit(0);
}

// ---------- 多订阅：合并 ----------
$yaml = merge_subs($subs);
if ($yaml === null) {
    exit(1);
}
if (file_put_contents($file, $yaml) === false) {
    fwrite(STDERR, "写入 {$file} 失败\n");
    exit(1);
}
// 记录订阅更新时间（unix 时间戳），供后台 proxy_get 展示
@file_put_contents($dir . '/sub_updated.txt', (string)time());
echo "配置已生成: {$file}（" . count($subs) . " 个订阅，分组已加前缀合并）\n";
