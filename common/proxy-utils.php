<?php
/**
 * 代理工具函数：流式处理、token 统计
 */
declare(strict_types=1);

require_once __DIR__ . '/router.php';

/**
 * 从 SSE chunk 中提取 usage（流式 token 统计）。
 * OpenAI 兼容流式响应最后会带一个含 usage 的 chunk；将其合并进 $usageRef。
 */
function capture_stream_usage(string $chunk, ?array $usageRef): ?array
{
    foreach (explode("\n", $chunk) as $line) {
        $line = trim($line);
        if (strncmp($line, 'data:', 5) !== 0) {
            continue;
        }
        $data = trim(substr($line, 5));
        if ($data === '' || $data === '[DONE]') {
            continue;
        }
        $j = json_decode($data, true);
        if (is_array($j) && isset($j['usage']) && is_array($j['usage'])) {
            $usageRef = $j['usage'];
        }
    }
    return $usageRef;
}

/**
 * 从上游响应中解析 token 统计（兼容 usage 直接字段与 prompt_tokens_details.cached_tokens）。
 * @return array ['prompt'=>int, 'completion'=>int, 'cached'=>int]
 */
function extract_usage_tokens(mixed $usage, bool $stream): array
{
    $out = ['prompt' => 0, 'completion' => 0, 'cached' => 0];
    if (!is_array($usage)) {
        return $out;
    }
    $out['prompt']     = (int)($usage['prompt_tokens'] ?? 0);
    $out['completion'] = (int)($usage['completion_tokens'] ?? 0);
    if (isset($usage['prompt_tokens_details']['cached_tokens'])) {
        $out['cached'] = (int)$usage['prompt_tokens_details']['cached_tokens'];
    } else {
        $out['cached'] = (int)($usage['cached_tokens'] ?? 0);
    }
    return $out;
}
