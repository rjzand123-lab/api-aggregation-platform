<?php
/**
 * 源级限流状态码：把 api_sources.rate_limit_codes 解析成状态码数组。
 *
 * 背景：429 是通用限流码，但部分上游用 503/529（过载）表达同一含义。
 * 源上留空 = 沿用默认仅 429；源上自定义 = 只认自定义的那几个码。
 *
 * 使用方：common/proxy-retry.php（判断整轮是否全被限流）、
 *         api/admin-routes/source-manage.php（保存前校验）。
 */
declare(strict_types=1);

/** 默认限流状态码（源未自定义时生效） */
const RATE_LIMIT_CODES_DEFAULT = [429];

/**
 * 解析「逗号分隔状态码」文本为去重后的合法状态码数组。
 * 空白、空项（含连续逗号）忽略；非 4xx/5xx 范围的值视为非法。
 *
 * @return array<int>|null 合法返回状态码数组（可能为空数组=沿用默认）；非法返回 null
 */
function rate_limit_codes_parse(string $raw): ?array
{
    $out = [];
    foreach (explode(',', $raw) as $piece) {
        $piece = trim($piece);
        if ($piece === '') {
            continue;
        }
        // 只接受纯数字，避免 "429,abc" 这类被静默吞掉
        if (!ctype_digit($piece)) {
            return null;
        }
        $code = (int)$piece;
        // 限流语义只对错误码成立：4xx（限流/配额）与 5xx（过载）之外的值没有意义
        if ($code < 400 || $code > 599) {
            return null;
        }
        $out[$code] = true;
    }
    return array_keys($out);
}

/**
 * 取某个源实际生效的限流状态码。
 * 源上未配置（空串）或配置无法解析 → 回落到默认 429，保证重试逻辑不会因脏数据失效。
 *
 * @param array $source api_sources 行
 * @return array<int>
 */
function rate_limit_codes_of(array $source): array
{
    $raw = trim((string)($source['rate_limit_codes'] ?? ''));
    if ($raw === '') {
        return RATE_LIMIT_CODES_DEFAULT;
    }
    $parsed = rate_limit_codes_parse($raw);
    if ($parsed === null || $parsed === []) {
        return RATE_LIMIT_CODES_DEFAULT;
    }
    return $parsed;
}
