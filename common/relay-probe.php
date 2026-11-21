<?php
/**
 * 反代渠道可达性探测（从 api/admin-routes/relay-status.php 拆出）
 *
 * 职责：探测结果读缓存（settings 表，TTL 300s）+ 对 host 发一次 HEAD。
 *
 * 探测策略：**先直连，失败再走全局代理**。原因（2026-11-09 实测）：
 *  - 国内渠道（qoder/iflow/AWS 部分端点）直连更快更稳，绕代理反而可能超时；
 *  - 境外渠道（Google/OpenAI）直连必超时，必须经代理才能判断「业务上是否可用」。
 * 所以单看直连会把境外渠道误报成「不可达」（而业务请求勾了「走代理」其实是通的）。
 * 返回的 via 字段告诉前端这次是直连还是代理成功的。
 *
 * 关联：common/proxy-config.php（全局代理配置）、api/admin-routes/relay-status.php（调用方）
 */
declare(strict_types=1);

require_once __DIR__ . '/settings.php';
require_once __DIR__ . '/proxy-config.php';

/** 探测结果缓存时长（秒）：300s 内复用，避免每次打开页面都去连上游 */
const RELAY_PROBE_TTL = 300;

/** 读取探测缓存；不存在、损坏或超过 TTL 一律 unknown */
function relay_probe_cache(string $id): array
{
    $unknown = ['state' => 'unknown', 'http' => 0, 'ms' => 0, 'checked_at' => 0, 'via' => ''];
    $raw = setting_get('relay_probe_' . $id, '');
    if ($raw === '') {
        return $unknown;
    }
    $j = json_decode($raw, true);
    if (!is_array($j)) {
        return $unknown;
    }
    $state = (string)($j['state'] ?? 'unknown');
    $checked = (int)($j['checked_at'] ?? 0);
    if ($checked <= 0 || time() - $checked > RELAY_PROBE_TTL || !in_array($state, ['ok', 'fail'], true)) {
        return $unknown;
    }
    return [
        'state'      => $state,
        'http'       => (int)($j['http'] ?? 0),
        'ms'         => (int)($j['ms'] ?? 0),
        'checked_at' => $checked,
        'via'        => (string)($j['via'] ?? ''),
    ];
}

/** 单次探测：HEAD 到 host（3 秒、不跟随重定向）；拿到任意 HTTP 状态即视为可达 */
function relay_probe_once(string $url, ?array $proxy): array
{
    $p = parse_url($url);
    $host = strtolower((string)($p['host'] ?? ''));
    $scheme = strtolower((string)($p['scheme'] ?? 'https'));
    $port = (int)($p['port'] ?? ($scheme === 'http' ? 80 : 443));
    if ($host === '') {
        return ['state' => 'fail', 'http' => 0, 'ms' => 0, 'checked_at' => time(), 'via' => ''];
    }
    $ch = curl_init($scheme . '://' . $host . ':' . $port . '/');
    curl_setopt_array($ch, [
        CURLOPT_NOBODY         => true,
        CURLOPT_RETURNTRANSFER => true,
        CURLOPT_HEADER         => false,
        CURLOPT_FOLLOWLOCATION => false,
        CURLOPT_CONNECTTIMEOUT => 3,
        CURLOPT_TIMEOUT        => 3,
        CURLOPT_SSL_VERIFYPEER => true,
        CURLOPT_SSL_VERIFYHOST => 2,
        CURLOPT_USERAGENT      => 'Mozilla/5.0 (compatible; RelayStatusProbe/1.0)',
    ]);
    $via = 'direct';
    if ($proxy !== null && !empty($proxy['host'])) {
        $type = (string)($proxy['type'] ?? 'http');
        $pu = $type . '://';
        if ((string)($proxy['user'] ?? '') !== '') {
            $pu .= rawurlencode((string)$proxy['user']) . ':' . rawurlencode((string)($proxy['pass'] ?? '')) . '@';
        }
        $pu .= $proxy['host'] . ':' . (int)($proxy['port'] ?? 0);
        curl_setopt($ch, CURLOPT_PROXY, $pu);
        $via = 'proxy';
    }
    curl_exec($ch);
    $errno = curl_errno($ch);
    $http = (int)curl_getinfo($ch, CURLINFO_RESPONSE_CODE);
    $ms = (int)round((float)curl_getinfo($ch, CURLINFO_TOTAL_TIME) * 1000);
    curl_close($ch);
    return ['state' => ($errno === 0 && $http > 0) ? 'ok' : 'fail', 'http' => $http, 'ms' => $ms,
        'checked_at' => time(), 'via' => $via];
}

/** 探测某渠道的上游域名：直连优先，失败且配置了全局代理时再经代理试一次 */
function relay_probe_host(string $url): array
{
    $r = relay_probe_once($url, null);
    if ($r['state'] === 'ok') {
        return $r;
    }
    $px = proxy_config();
    if (is_array($px) && !empty($px['host'])) {
        $r2 = relay_probe_once($url, $px);
        if ($r2['state'] === 'ok') {
            return $r2;
        }
    }
    return $r;
}
