<?php
/**
 * 多订阅合并 - 辅助函数：订阅拉取、YAML 段落/名称/节点提取
 * 被 proxy/gen-config-merge.php require。
 */
declare(strict_types=1);

/** 拉取订阅内容（多 UA 尝试），返回 YAML 字符串或 false */
function merge_fetch_sub(string $subUrl): string|false
{
    $uas = ['clash-verge/v2.0.0', 'mihomo/1.18.0', 'ClashforWindows/0.20.39'];
    foreach ($uas as $ua) {
        $ch = curl_init($subUrl);
        curl_setopt_array($ch, [
            CURLOPT_RETURNTRANSFER => true,
            CURLOPT_FOLLOWLOCATION => true,
            CURLOPT_TIMEOUT        => 30,
            CURLOPT_CONNECTTIMEOUT => 10,
            CURLOPT_USERAGENT      => $ua,
            CURLOPT_SSL_VERIFYPEER => false,
        ]);
        $body = curl_exec($ch);
        $http = (int)curl_getinfo($ch, CURLINFO_RESPONSE_CODE);
        curl_close($ch);
        if ($body !== false && $http < 400 && strpos($body, 'proxies:') !== false) {
            return $body;
        }
    }
    return false;
}

/** 提取 YAML 中某顶层段（如 proxies/proxy-groups）的所有行 */
function merge_extract_section(string $yaml, string $section): array
{
    $lines = explode("\n", $yaml);
    $out = [];
    $in = false;
    foreach ($lines as $line) {
        if (preg_match('/^' . preg_quote($section, '/') . ':/', $line)) {
            $in = true;
            continue;
        }
        if ($in) {
            if (preg_match('/^[A-Za-z0-9_-]+:/', $line) && strpos($line, '    ') !== 0) {
                break;
            }
            if (trim($line) === '') {
                continue;
            }
            $out[] = $line;
        }
    }
    return $out;
}

/** 从行内格式 `- { name: X, ... }` 提取 name */
function merge_extract_name(string $line): string
{
    if (preg_match('/name:\s*[\'"]?([^\'",}]+)/', $line, $m)) {
        return trim($m[1]);
    }
    return '';
}

/** 从 proxy-group 行提取 proxies 列表 */
function merge_extract_proxies(string $line): array
{
    if (preg_match('/proxies:\s*\[(.*?)\]/', $line, $m)) {
        $items = preg_split('/,\s*(?=(?:[^\']*\'[^\']*\')*[^\']*$)/', $m[1]);
        $out = [];
        foreach ($items as $it) {
            $it = trim($it, " \t'\"");
            if ($it !== '') {
                $out[] = $it;
            }
        }
        return $out;
    }
    return [];
}
