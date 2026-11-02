<?php
/**
 * 全局代理配置管理（后台「代理设置」）。
 * 支持两种模式：
 *   mihomo：用 Clash 订阅链接 + 本地 mihomo 代理（自动测速选可用节点，国内直连/国外走代理）
 *   manual：手动填固定代理地址
 * 配置存 settings 表（key=proxy），带 APCu→Redis→DB 三级缓存。
 * 被 common/proxy.php require。
 */
declare(strict_types=1);

/**
 * 读取全局代理配置（后台「代理设置」管理，settings 表存储）。
 * @return array|null 实际可用的代理配置 ['type','host','port','user','pass']；未配置返回 null
 */
function proxy_config(): ?array
{
    if (isset($GLOBALS['__proxy_cfg_loaded'])) {
        return $GLOBALS['__proxy_cfg'] ?? null;
    }
    $GLOBALS['__proxy_cfg_loaded'] = true;
    $mem = null;
    // L1: APCu（进程内存，10s TTL）
    if (apcu_avail()) {
        $v = apcu_fetch('proxy_config');
        if ($v !== false) {
            $GLOBALS['__proxy_cfg'] = is_array($v) ? $v : null;
            return $GLOBALS['__proxy_cfg'];
        }
    }
    // L2: Redis
    $r = redis();
    if ($r) {
        try {
            $cached = $r->get('proxy_config');
            if ($cached !== false) {
                $GLOBALS['__proxy_cfg'] = json_decode($cached, true) ?: null;
                if (apcu_avail()) { try { apcu_store('proxy_config', $GLOBALS['__proxy_cfg'], 10); } catch (\Throwable $e) {} }
                return $GLOBALS['__proxy_cfg'];
            }
        } catch (\Throwable $e) { /* Redis 异常，降级走 DB */ }
    }
    // L3: DB（settings 表）
    if (db_has_table('settings')) {
        $stmt = db()->prepare('SELECT svalue FROM settings WHERE skey = ?');
        $stmt->execute(['proxy']);
        $val = $stmt->fetchColumn();
        if ($val !== false && $val !== null && $val !== '') {
            $mem = json_decode((string)$val, true) ?: null;
        }
    }
    // 兜底：config.php 的 proxy 配置（安装系统生成，可手动编辑）
    if ($mem === null) {
        $mem = proxy_config_from_file();
    }
    // 解析为实际可用代理地址
    $mem = proxy_resolve($mem);
    $GLOBALS['__proxy_cfg'] = $mem;
    if ($r && $mem !== null) {
        try { $r->setex('proxy_config', 30, json_encode($mem, JSON_UNESCAPED_UNICODE)); } catch (\Throwable $e) {}
    }
    if (apcu_avail()) { try { apcu_store('proxy_config', $mem, 10); } catch (\Throwable $e) {} }
    return $mem;
}

/**
 * 将存储的代理配置解析为实际可用地址。
 * mihomo 模式：返回本地 mihomo 代理端口（mihomo 由 cron 保活，无需 PHP 启动）。
 * manual 模式：返回手动填写的地址。
 */
function proxy_resolve(?array $cfg): ?array
{
    if ($cfg === null) {
        return null;
    }
    $mode = (string)($cfg['mode'] ?? 'manual');
    if ($mode === 'mihomo') {
        $port = (int)($cfg['port'] ?? 7890);
        if ($port < 1) {
            return null;
        }
        return ['type' => 'http', 'host' => '127.0.0.1', 'port' => $port, 'user' => '', 'pass' => ''];
    }
    // manual 模式
    $host = trim((string)($cfg['host'] ?? ''));
    $port = (int)($cfg['port'] ?? 0);
    if ($host === '' || $port < 1) {
        return null;
    }
    return [
        'type' => (string)($cfg['type'] ?? 'http'),
        'host' => $host,
        'port' => $port,
        'user' => (string)($cfg['user'] ?? ''),
        'pass' => (string)($cfg['pass'] ?? ''),
    ];
}

/** 读取订阅链接列表（settings 表 proxy 配置的 sub_url 字段，支持多个订阅）。返回 URL 数组。 */
function proxy_sub_url(): array
{
    if (db_has_table('settings')) {
        $stmt = db()->prepare('SELECT svalue FROM settings WHERE skey = ?');
        $stmt->execute(['proxy']);
        $val = $stmt->fetchColumn();
        if ($val !== false && $val !== null && $val !== '') {
            $cfg = json_decode((string)$val, true);
            if (is_array($cfg)) {
                $sub = $cfg['sub_url'] ?? [];
                // 兼容旧版单字符串存储
                if (is_string($sub)) {
                    $sub = $sub === '' ? [] : [$sub];
                }
                if (is_array($sub)) {
                    $out = [];
                    foreach ($sub as $u) {
                        $u = trim((string)$u);
                        if ($u !== '') {
                            $out[] = $u;
                        }
                    }
                    return $out;
                }
            }
        }
    }
    return [];
}

/** 从 config.php 读取代理配置（settings 表未配置时的兜底） */
function proxy_config_from_file(): ?array
{
    $cfg = $GLOBALS['config'] ?? [];
    $p = $cfg['proxy'] ?? [];
    if (empty($p['host'])) {
        return null;
    }
    return [
        'type' => (string)($p['type'] ?? 'http'),
        'host' => (string)$p['host'],
        'port' => (int)($p['port'] ?? 0),
        'user' => (string)($p['user'] ?? ''),
        'pass' => (string)($p['pass'] ?? ''),
    ];
}

/**
 * 保存全局代理配置（后台「代理设置」调用）。
 * @param array $cfg 支持两种模式：
 *   mihomo: ['mode'=>'mihomo','sub_url'=>订阅链接,'port'=>本地端口,'tun_enable'=>是否启用TUN]
 *   manual: ['mode'=>'manual','type','host','port','user','pass']
 */
function proxy_config_save(array $cfg): void
{
    $mode = (string)($cfg['mode'] ?? 'manual');
    if ($mode === 'mihomo') {
        // 订阅链接支持多个：数组或逗号/换行分隔的字符串
        $subs = $cfg['sub_url'] ?? [];
        if (is_string($subs)) {
            $subs = preg_split('/[\r\n,]+/', $subs) ?: [];
        }
        $subList = [];
        foreach ((array)$subs as $u) {
            $u = trim((string)$u);
            if ($u !== '') {
                $subList[] = $u;
            }
        }
        $save = [
            'mode'       => 'mihomo',
            'sub_url'    => $subList,
            'port'       => (int)($cfg['port'] ?? 7890),
            'tun_enable' => !empty($cfg['tun_enable']),
        ];
        // 同步订阅链接到文件（cron 更新订阅时读取，CLI 无数据库连接），每行一个
        $subFile = dirname(__DIR__) . '/proxy/sub_url.txt';
        @file_put_contents($subFile, implode("\n", $subList));
    } else {
        $save = [
            'mode' => 'manual',
            'type' => in_array((string)($cfg['type'] ?? ''), ['http', 'https', 'socks4', 'socks5'], true) ? (string)$cfg['type'] : 'http',
            'host' => trim((string)($cfg['host'] ?? '')),
            'port' => (int)($cfg['port'] ?? 0),
            'user' => (string)($cfg['user'] ?? ''),
            'pass' => (string)($cfg['pass'] ?? ''),
        ];
    }
    $json = json_encode($save, JSON_UNESCAPED_UNICODE);
    $stmt = db()->prepare('INSERT INTO settings (skey, svalue) VALUES (?, ?) ON DUPLICATE KEY UPDATE svalue = VALUES(svalue)');
    $stmt->execute(['proxy', $json]);
    // 重置本进程静态缓存 + 清跨进程缓存，立即让所有 worker 读到新代理
    unset($GLOBALS['__proxy_cfg_loaded'], $GLOBALS['__proxy_cfg']);
    cache_clear('all');
}