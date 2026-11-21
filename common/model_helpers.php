<?php
/**
 * 模型 / 配置工具函数
 */
declare(strict_types=1);

/**
 * 解析后台文本域的 JSON（数组或对象）。
 * 空串视为 []；解析失败返回 null。
 */
function json_parse_textarea(string $raw): ?string
{
    $raw = trim($raw);
    if ($raw === '') {
        return '[]';
    }
    $decoded = json_decode($raw, true);
    if ($decoded === null || !(is_array($decoded) || is_object($decoded))) {
        return null;
    }
    return json_encode($decoded, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES);
}

/**
 * 模型列表输入归一化为 JSON 数组字符串。
 * 兼容三种输入：JSON 数组字符串（["a","b"]）/ 逗号分隔文本（a, b）/ PHP 数组。
 * 去重、去空，保持输入顺序。
 */
function models_to_json(mixed $in): string
{
    $arr = [];
    if (is_array($in)) {
        $arr = $in;
    } elseif (is_string($in)) {
        $trim = trim($in);
        if ($trim === '') {
            return '[]';
        }
        $dec = json_decode($trim, true);
        if (is_array($dec)) {
            $arr = $dec;
        } else {
            $arr = explode(',', $trim);
        }
    }
    $out = [];
    foreach ($arr as $m) {
        $m = trim((string)$m);
        if ($m !== '') {
            $out[] = $m;
        }
    }
    return json_encode(array_values(array_unique($out)), JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES);
}
