<?php
/** 代理和 mihomo 管理路由 */
declare(strict_types=1);

if ($route === 'proxy_get') {
    $raw = null;
    if (db_has_table('settings')) {
        $stmt = db()->prepare('SELECT svalue FROM settings WHERE skey = ?');
        $stmt->execute(['proxy']);
        $val = $stmt->fetchColumn();
        if ($val !== false && $val !== null && $val !== '') {
            $raw = json_decode((string)$val, true);
        }
    }
    $raw = is_array($raw) ? $raw : ['mode' => 'manual', 'type' => 'http', 'host' => '', 'port' => 0, 'user' => '', 'pass' => ''];
    $raw['mihomo_running'] = proxy_mihomo_running();
    // 订阅更新时间：读取 proxy/sub_updated.txt（cron 更新订阅成功后写入），按订阅数展开成数组
    $subFile = dirname(__DIR__, 2) . '/proxy/sub_updated.txt';
    $subTs = (int)trim((string)@file_get_contents($subFile));
    $subs = $raw['sub_url'] ?? [];
    if (is_string($subs)) { $subs = $subs === '' ? [] : [$subs]; }
    $subs = is_array($subs) ? array_values($subs) : [];
    $raw['sub_updated'] = $subTs > 0 ? array_fill(0, count($subs), $subTs) : [];
    api_ok($raw);
}

if ($route === 'proxy_save') {
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $b = api_body();
    $mode = (string)($b['mode'] ?? 'manual');
    if ($mode === 'mihomo') {
        $subs = $b['sub_url'] ?? [];
        if (is_string($subs)) {
            $subs = preg_split('/[\r\n,]+/', $subs) ?: [];
        }
        $subList = [];
        foreach ((array)$subs as $u) {
            $u = trim((string)$u);
            if ($u === '') { continue; }
            if (!filter_var($u, FILTER_VALIDATE_URL)) {
                api_err('订阅链接不合法: ' . $u);
            }
            $subList[] = $u;
        }
        if (!$subList) { api_err('请至少填写一个订阅链接'); }
        $port = (int)($b['port'] ?? 7890);
        if ($port < 1 || $port > 65535) { api_err('代理端口不合法（1-65535）'); }
        $tunEnable = !empty($b['tun_enable']);
        
        // 读取测速配置
        $speedTestInterval = (int)($b['speed_test_interval'] ?? 86400); // 默认24小时
        if ($speedTestInterval < 300) $speedTestInterval = 300; // 最小5分钟
        if ($speedTestInterval > 604800) $speedTestInterval = 604800; // 最大7天
        
        $speedTestUrl = trim((string)($b['speed_test_url'] ?? 'http://www.gstatic.com/generate_204'));
        if (!$speedTestUrl) {
            $speedTestUrl = 'http://www.gstatic.com/generate_204'; // 默认
        }
        
        proxy_config_save([
            'mode' => 'mihomo', 
            'sub_url' => $subList, 
            'port' => $port, 
            'tun_enable' => $tunEnable,
            'speed_test_interval' => $speedTestInterval,
            'speed_test_url' => $speedTestUrl,
        ]);
    } else {
        $host = trim((string)($b['host'] ?? ''));
        $port = (int)($b['port'] ?? 0);
        if ($host !== '' && ($port < 1 || $port > 65535)) { api_err('代理端口不合法（1-65535）'); }
        proxy_config_save([
            'mode' => 'manual',
            'type' => (string)($b['type'] ?? 'http'),
            'host' => $host,
            'port' => $port,
            'user' => (string)($b['user'] ?? ''),
            'pass' => (string)($b['pass'] ?? ''),
        ]);
    }
    api_ok();
}

if ($route === 'mihomo_control') {
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $b = api_body();
    $act = (string)($b['action'] ?? 'status');
    $dir = dirname(__DIR__, 2) . '/proxy';
    if (!is_file($dir . '/mihomo')) { api_err('mihomo 未安装（proxy/mihomo 不存在）', 500); }
    if ($act === 'start') {
        @unlink($dir . '/stop.flag');
    } elseif ($act === 'stop') {
        @file_put_contents($dir . '/stop.flag', '1');
    } elseif ($act === 'update') {
        if (proxy_sub_url() === []) { api_err('未配置订阅链接'); }
        @file_put_contents($dir . '/update.flag', '1');
    }
    api_ok(['message' => '已提交，cron 将在 1 分钟内处理', 'running' => proxy_mihomo_running()]);
}

if ($route === 'proxy_nodes') {
    if (!proxy_mihomo_running()) {
        api_ok(['running' => false, 'nodes' => [], 'groups' => [], 'ai_now' => '']);
    }
    $d = mihomo_nodes();
    api_ok(['running' => true] + $d);
}

if ($route === 'proxy_node_select') {
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $b = api_body();
    $group = (string)($b['group'] ?? 'AI服务');
    $node = (string)($b['node'] ?? '');
    if ($node === '') { api_err('节点名不能为空'); }
    if (!mihomo_select($group, $node)) {
        api_err('切换节点失败（mihomo 未运行或节点不存在）', 500);
    }
    api_ok(['now' => $node]);
}
