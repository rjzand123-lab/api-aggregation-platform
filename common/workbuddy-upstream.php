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
require_once __DIR__ . '/relay-device.php';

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
    // 设备身份「一台设备一个账号」：按 uid 派生本账号专属的机器/会话 ID
    // （chat 与 billing 两路都必须带同一份，见 workbuddy_device_headers()）
    foreach (workbuddy_device_headers($uid) as $h) {
        $headers[] = $h;
    }
    // uid / domain / enterprise 缺失时按官方约定发 X-No-* 标记，而不是留空
    // （对照 DSH 插件 chatHeaders() 的 X-No-* 约定，2026-11-02 复测一致）
    $enterprise = (string)($cred['enterpriseId'] ?? '');
    $headers[] = $uid !== '' ? 'X-User-Id: ' . $uid : 'X-No-User-Id: 1';
    $headers[] = $enterprise !== '' ? 'X-Enterprise-Id: ' . $enterprise : 'X-No-Enterprise-Id: 1';
    $headers[] = $domain !== '' ? 'X-Domain: ' . $domain : 'X-No-Department-Info: 1';
    // 客户端版本（官方桌面端会带；缺失时上游不拒，但带上更接近真实客户端）
    $headers[] = 'X-IDE-Version: ' . WORKBUDDY_CLIENT_VERSION;

    // 国际版网关（www.workbuddy.ai）自 5.7 起抽样校验会话头：缺 X-Conversation-*
    // 直接回 400/11128「This call failed channel verification」。
    // 国区（copilot.tencent.com）不校验，官方也不发，故只在国际版补齐。
    if (workbuddy_region($domain) === 'global') {
        foreach (['X-Conversation-ID', 'X-Conversation-Request-ID', 'X-Conversation-Message-ID', 'X-Root-Request-ID'] as $hk) {
            $headers[] = $hk . ': ' . workbuddy_uuid4();
        }
    }
    return $headers;
}

/** 官方桌面客户端版本号（与 DSH 插件 CLIENT_VERSION 对齐） */
const WORKBUDDY_CLIENT_VERSION = '5.7.6';

/**
 * 设备身份头（chat 与 billing 共用）：一台设备一个账号。
 *
 * 上游把设备号当风控维度——同一台机器反复换号容易被标记，所以按 uid 派生
 * 本账号专属的机器/会话 ID（算法见 common/relay-device.php）。uid 为空或盐
 * 不可用时整组不发，绝不发半对（真实客户端不会只发一个）。
 *
 * @return array<int,string> 形如 "X-Machine-ID: ..." 的字符串数组
 */
function workbuddy_device_headers(string $uid): array
{
    $dev = relay_device_workbuddy($uid);
    if ($dev['machineId'] === '' || $dev['sessionId'] === '') {
        return [];
    }
    return ['X-Machine-ID: ' . $dev['machineId'], 'X-Session-ID: ' . $dev['sessionId']];
}

/** 生成 RFC4122 v4 UUID（会话头用，无需密码学强度） */
function workbuddy_uuid4(): string
{
    $b = random_bytes(16);
    $b[6] = chr((ord($b[6]) & 0x0f) | 0x40);
    $b[8] = chr((ord($b[8]) & 0x3f) | 0x80);
    return vsprintf('%s%s-%s-%s-%s-%s%s%s', str_split(bin2hex($b), 4));
}

/**
 * 修正请求体以适配 WorkBuddy 上游。
 *
 * 四处改写（与 DSH 插件 prepareChatBody / prepareInternationalChatBody 对齐）：
 *   1. 强制 stream=true —— 上游只走 SSE
 *   2. role=developer → system —— 上游拒绝 developer 角色（国区 400/11128）
 *   3. 抹掉系统提示里的 "DeepSeek Harness" 字样 —— 上游抽样拦截该指纹
 *   4. 国际版补首条 system —— 首条不是 system 时上游直接 400/11128
 *      「first message is not system prompt」（2026-11-02 实测）
 *
 * @param array  $body    已按源映射的请求体（OpenAI chat 形状）
 * @param string $domain  凭据 domain，用于判定国区/国际版
 * @return array 修正后的请求体
 */
function workbuddy_prepare_body(array $body, string $domain = ''): array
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
        // 国际版网关额外要求：首条必须是 system，否则 400/11128。
        // 前置而非合并——已有消息顺序与措辞一律不动（与插件行为一致）。
        // 注意：这一步必须在 developer→system 改写之后判断，否则首条 developer
        // 刚被改写就漏判。
        if (workbuddy_region($domain) === 'global') {
            $first = $body['messages'][0] ?? null;
            $firstRole = is_array($first) ? (string)($first['role'] ?? '') : '';
            if (is_array($body['messages']) && $firstRole !== 'system') {
                array_unshift($body['messages'], [
                    'role'    => 'system',
                    'content' => 'You are a helpful assistant.',
                ]);
            }
        }
        $body['messages'] = array_values($body['messages']);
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
