<?php
/**
 * WorkBuddy 上游请求头构造（protocol=workbuddy 专用）
 *
 * WorkBuddy 上游是 OpenAI 方言（/v2/chat/completions，标准 SSE），
 * 与普通 OpenAI 源的唯一差别是**鉴权头不是单个 Bearer**，而是一整套
 * 官方客户端身份头。缺任何一个都可能被上游按「非官方客户端」拒绝。
 *
 * 头清单来源：DSH 插件 dsh-workbuddy-trae-qoder-connect 的 chatHeaders()
 * （实测 2026-11-02 对 copilot.tencent.com 有效）。
 *
 * 关联文件：
 *   - common/workbuddy-auth.php   提供 token / uid / domain
 *   - common/proxy-upstream.php   upstream_build_request 按 protocol 分派到本文件
 */
declare(strict_types=1);

require_once __DIR__ . '/workbuddy-auth.php';

/** 官方客户端 UA（上游会校验，缺失/异常可能被拒） */
const WORKBUDDY_CLIENT_UA = 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) WorkBuddy/5.7.0 Chrome/128.0.0.0 Electron/32.0.0 Safari/537.36';

/**
 * 构造 WorkBuddy 上游请求头。
 *
 * @param array  $cred      workbuddy_resolve_credential() 返回的凭据
 * @param string $upstreamKey 原始密钥明文（凭据解析失败时的兜底：当裸 token 用）
 * @return array<string> 形如 "Header: value" 的字符串数组
 */
function workbuddy_upstream_headers(array $cred, string $upstreamKey): array
{
    $token  = (string)($cred['accessToken'] ?? '');
    if ($token === '') {
        $token = trim($upstreamKey);
    }
    $uid    = (string)($cred['uid'] ?? '');
    $domain = (string)($cred['domain'] ?? '');
    $origin = workbuddy_origin($domain);

    $headers = [
        'Accept: application/json, text/plain, */*',
        'Content-Type: application/json',
        'X-Requested-With: XMLHttpRequest',
        'Origin: ' . $origin,
        'Referer: ' . $origin . '/',
        'User-Agent: ' . WORKBUDDY_CLIENT_UA,
        // 官方桌面客户端的身份块（上游据此判定请求来源）
        'X-Product: SaaS',
        'X-IDE-Type: WorkBuddy',
        'X-IDE-Name: WorkBuddy',
        'X-Private-Data: true',
        'x-codebuddy-request: 1',
        'X-Agent-Intent: craft',
        'X-Agent-Purpose: conversation',
        'Authorization: Bearer ' . $token,
    ];
    // uid / domain 缺失时按官方约定发 X-No-* 标记，而不是留空
    $headers[] = $uid !== '' ? 'X-User-Id: ' . $uid : 'X-No-User-Id: 1';
    $headers[] = $domain !== '' ? 'X-Domain: ' . $domain : 'X-No-Department-Info: 1';
    return $headers;
}

/**
 * 修正请求体以适配 WorkBuddy 上游。
 *
 * 三处改写（与 DSH 插件 prepareChatBody 对齐）：
 *   1. 强制 stream=true —— 上游只走 SSE
 *   2. role=developer → system —— 上游拒绝 developer 角色（400/11128）
 *   3. 抹掉系统提示里的 "DeepSeek Harness" 字样 —— 上游抽样拦截该指纹
 *
 * @param array $body 已按源映射的请求体（OpenAI chat 形状）
 * @return array 修正后的请求体
 */
function workbuddy_prepare_body(array $body): array
{
    $body['stream'] = true;

    if (isset($body['messages']) && is_array($body['messages'])) {
        foreach ($body['messages'] as $i => $msg) {
            if (!is_array($msg)) {
                continue;
            }
            if (($msg['role'] ?? '') === 'developer') {
                $body['messages'][$i]['role'] = 'system';
            }
            // 抹指纹：只处理字符串内容，数组内容（多模态）原样保留
            if (isset($msg['content']) && is_string($msg['content'])) {
                $body['messages'][$i]['content'] = workbuddy_strip_fingerprint($msg['content']);
            }
        }
    }
    return $body;
}

/**
 * 从文本中移除 "DeepSeek Harness" 指纹。
 *
 * 上游对自报 DeepSeek Harness 客户端的请求做抽样拦截（400/11128）。
 * 这里把该词组替换为中性表述，语义不变但指纹消失。
 * 大小写不敏感，容忍中间多余空格。
 */
function workbuddy_strip_fingerprint(string $text): string
{
    if ($text === '' || stripos($text, 'deepseek') === false) {
        return $text;
    }
    return (string)preg_replace(
        '/\bDeepSeek\s+Harness\b/i',
        'AI coding agent',
        $text
    );
}
