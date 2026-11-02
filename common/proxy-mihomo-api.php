<?php
/**
 * mihomo（Clash Meta 内核）本地代理核心 API：连通检测、API 调用、节点列表、节点切换
 * 被 common/proxy-mihomo.php require。
 * mihomo 由 cron 保活（proxy/keepalive.sh），PHP 只通过本地 API 读取/切换节点。
 */
declare(strict_types=1);

/** 本地 mihomo 代理是否在运行 */
function proxy_mihomo_running(): bool
{
    $conn = @fsockopen('127.0.0.1', 7890, $errno, $errstr, 1);
    if ($conn) { fclose($conn); return true; }
    return false;
}

/** 调用 mihomo 本地 API（127.0.0.1:9091）。返回解析后的 JSON 数组，失败返回 null。 */
function mihomo_api(string $path, string $method = 'GET', ?array $body = null): ?array
{
    if (!proxy_mihomo_running()) {
        return null;
    }
    $ch = curl_init('http://127.0.0.1:9091' . $path);
    $opts = [
        CURLOPT_RETURNTRANSFER => true,
        // 本地 mihomo API 正常毫秒级响应；收紧超时防止 mihomo 假死/重启时
        // 后台节点管理请求被拖住几十秒（曾导致 PHP-FPM worker 被占满、全后台"加载中"）
        CURLOPT_CONNECTTIMEOUT => 1,
        CURLOPT_TIMEOUT        => 3,
        CURLOPT_CUSTOMREQUEST  => $method,
    ];
    if ($body !== null) {
        $opts[CURLOPT_POSTFIELDS] = json_encode($body, JSON_UNESCAPED_UNICODE);
        $opts[CURLOPT_HTTPHEADER] = ['Content-Type: application/json'];
    }
    curl_setopt_array($ch, $opts);
    $resp = curl_exec($ch);
    $http = (int)curl_getinfo($ch, CURLINFO_RESPONSE_CODE);
    curl_close($ch);
    if ($resp === false || $http >= 400) {
        return null;
    }
    // 2xx 成功：即使 body 为空（如 PUT 切换节点返回 204）也视为成功，返回空数组而非 null
    if ($resp === '' || $resp === null) {
        return [];
    }
    $j = json_decode((string)$resp, true);
    return is_array($j) ? $j : null;
}

/**
 * 获取 mihomo 节点列表（含延迟、类型、当前选中）。
 * @return array ['nodes'=>[['name','type','delay','alive'],...], 'groups'=>[分组名=>['now'=>当前选中,'all'=>节点列表]], 'ai_now'=>AI服务当前选中]
 */
function mihomo_nodes(): array
{
    $data = mihomo_api('/proxies');
    $nodes = [];
    $groups = [];
    $aiNow = '';
    if ($data !== null) {
        foreach ($data['proxies'] ?? [] as $name => $p) {
            $type = (string)($p['type'] ?? '');
            if (in_array($type, ['Vless', 'Trojan', 'Hysteria2', 'Shadowsocks', 'Vmess', 'Http', 'Socks5'], true)) {
                // 取最近一次延迟；delay<=0（mihomo 对失败测试记录 0）视为无有效延迟
                $delay = null;
                $hist = $p['history'] ?? [];
                if (is_array($hist) && $hist) {
                    $last = end($hist);
                    $lastDelay = isset($last['delay']) ? (int)$last['delay'] : 0;
                    $delay = $lastDelay > 0 ? $lastDelay : null;
                }
                $nodes[] = [
                    'name'  => (string)$name,
                    'type'  => $type,
                    'delay' => $delay,
                    'alive' => !empty($p['alive']),
                ];
            } elseif (in_array($type, ['Selector', 'URLTest', 'Fallback'], true)) {
                $groups[(string)$name] = [
                    'now' => (string)($p['now'] ?? ''),
                    'all' => is_array($p['all'] ?? null) ? array_values($p['all']) : [],
                ];
                if ($name === 'AI服务') {
                    $aiNow = (string)($p['now'] ?? '');
                }
            }
        }
    }
    return ['nodes' => $nodes, 'groups' => $groups, 'ai_now' => $aiNow];
}

/** 切换 mihomo 分组选中的节点（如 AI服务 分组）。成功返回 true。 */
function mihomo_select(string $group, string $node): bool
{
    // 已是当前选中节点：mihomo 对「切换到当前节点」返回 400，直接视为成功
    $cur = mihomo_api('/proxies/' . rawurlencode($group));
    if (is_array($cur) && ($cur['now'] ?? '') === $node) {
        return true;
    }
    return mihomo_api('/proxies/' . rawurlencode($group), 'PUT', ['name' => $node]) !== null;
}
