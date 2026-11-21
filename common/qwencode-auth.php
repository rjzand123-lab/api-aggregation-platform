<?php
/**
 * Qwen Code 凭据结构 + PKCE（protocol=qwen-code 专用）
 *
 * 凭据明文 JSON 形状（存 source_keys.key_value，AES-256-GCM 密文）：
 *   {"accessToken":"...","refreshToken":"...","expiresAtMs":1796...,
 *    "resourceUrl":"https://...","deviceCode":"..."}
 * deviceCode 只在设备码登录流程中记录（可选），resourceUrl 是 OAuth 返回的
 * 区域网关地址（官方 CLI 用它拼推理地址；缺省回落 dashscope）。
 *
 * 本文件只做纯函数，不联网、不写库（设备码/刷新/落库见 common/qwencode-token.php）。
 * 常量来自 docs/relay-providers-research.md 3.4 节，并与 Qwen Code 0.27.0
 * 官方实现（dist chunk: QWEN_OAUTH_*）逐字核对：设备码与换 token 都是
 * application/x-www-form-urlencoded，不是 JSON。
 *
 * 关联：common/qwencode-token.php、common/qwencode-upstream.php、
 *       common/qwencode-catalog.php、common/relay.php
 */
declare(strict_types=1);

/** 官方桌面客户端 client_id（公开的客户端标识，非密钥） */
const QWEN_CLIENT_ID = 'f0304373b74a44d2b584a3fb70ca9e56';
/** 申请的权限范围 */
const QWEN_SCOPE = 'openid profile email model.completion';
/** OAuth 主机 */
const QWEN_OAUTH_BASE = 'https://chat.qwen.ai';
/** 设备码端点 */
const QWEN_DEVICE_CODE_URL = QWEN_OAUTH_BASE . '/api/v1/oauth2/device/code';
/** 换 token / 刷新端点 */
const QWEN_TOKEN_URL = QWEN_OAUTH_BASE . '/api/v1/oauth2/token';
/** 设备码 grant_type */
const QWEN_DEVICE_GRANT = 'urn:ietf:params:oauth:grant-type:device_code';
/** 提前续期阈值：报告要求 token 短效，提前 30s 刷新 */
const QWEN_REFRESH_AHEAD_MS = 30000;
/** 本地 code_verifier 映射保留时长（秒），报告要求 10 分钟后清理 */
const QWEN_VERIFIER_TTL = 600;
/** 官方 CLI 版本号（UA 用；上游只要求形如 QwenCode/x.y.z） */
const QWEN_CLIENT_VERSION = '0.27.0';
/** 缺省推理基址（报告 3.4：标准 OpenAI 兼容；官方 CLI 的 DEFAULT_DASHSCOPE_BASE_URL） */
const QWEN_DEFAULT_BASE_URL = 'https://dashscope.aliyuncs.com/compatible-mode/v1';
/** 对话路径（拼在基址后） */
const QWEN_CHAT_PATH = '/chat/completions';

/** 缺省完整对话地址（后台「上游完整URL」预填值） */
function qwen_default_chat_url(): string
{
    return QWEN_DEFAULT_BASE_URL . QWEN_CHAT_PATH;
}

/**
 * 生成一对 PKCE 参数（RFC 7636 S256）。
 * @return array{verifier:string,challenge:string}
 */
function qwen_pkce_pair(): array
{
    $verifier = rtrim(strtr(base64_encode(random_bytes(32)), '+/', '-_'), '=');
    $challenge = rtrim(strtr(base64_encode(hash('sha256', $verifier, true)), '+/', '-_'), '=');
    return ['verifier' => $verifier, 'challenge' => $challenge];
}

/**
 * 解析明文凭据；也接受裸 access token（此时无法自动续期）。
 * @return array{accessToken:string,refreshToken:string,expiresAtMs:int,resourceUrl:string,deviceCode:string}|null
 */
function qwen_parse_credential(string $plain): ?array
{
    $plain = trim($plain);
    if ($plain === '' || strlen($plain) > 8192) {
        return null;
    }
    if ($plain[0] !== '{') {
        // 裸 token：长度合理才接受，避免把任意文本当 token 发给上游
        if (!preg_match('/^[A-Za-z0-9._~-]{16,4096}$/', $plain)) {
            return null;
        }
        return [
            'accessToken'  => $plain,
            'refreshToken' => '',
            'expiresAtMs'  => 0,
            'resourceUrl'  => '',
            'deviceCode'   => '',
        ];
    }
    $j = json_decode($plain, true);
    if (!is_array($j)) {
        return null;
    }
    $token = trim((string)($j['accessToken'] ?? $j['access_token'] ?? ''));
    if ($token === '' || strlen($token) > 4096) {
        return null;
    }
    return [
        'accessToken'  => $token,
        'refreshToken' => trim((string)($j['refreshToken'] ?? $j['refresh_token'] ?? '')),
        'expiresAtMs'  => (int)($j['expiresAtMs'] ?? $j['expiry_date'] ?? 0),
        'resourceUrl'  => trim((string)($j['resourceUrl'] ?? $j['resource_url'] ?? '')),
        'deviceCode'   => trim((string)($j['deviceCode'] ?? '')),
    ];
}

/** 序列化凭据（写库 / 返回管理员；空字段不落库） */
function qwen_serialize_credential(array $c): string
{
    $out = [
        'accessToken'  => (string)($c['accessToken'] ?? ''),
        'refreshToken' => (string)($c['refreshToken'] ?? ''),
        'expiresAtMs'  => (int)($c['expiresAtMs'] ?? 0),
    ];
    foreach (['resourceUrl', 'deviceCode'] as $k) {
        if ((string)($c[$k] ?? '') !== '') {
            $out[$k] = (string)$c[$k];
        }
    }
    return (string)json_encode($out, JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE);
}

/**
 * 解析上游 expires_in / expires_at 为毫秒时间戳；无法判定时返回 0。
 * 官方 CLI 用 expires_in（秒）→ expiry_date = now + expires_in*1000。
 */
function qwen_token_expiry(array $doc): int
{
    $in = $doc['expires_in'] ?? null;
    if (is_numeric($in) && (float)$in > 0) {
        return (int)((time() + (float)$in) * 1000);
    }
    $at = $doc['expires_at'] ?? null;
    if (is_numeric($at)) {
        $n = (float)$at;
        return $n < 1e12 ? (int)($n * 1000) : (int)$n;
    }
    return 0;
}

/** 距过期不足阈值（或有效期未知但带 refresh 时）判定需要续期 */
function qwen_needs_refresh(array $cred): bool
{
    $exp = (int)($cred['expiresAtMs'] ?? 0);
    if ($exp <= 0) {
        return false; // 有效期未知：交给上游 401 后由管理员重新登录，不盲目刷新
    }
    return $exp - (int)(microtime(true) * 1000) < QWEN_REFRESH_AHEAD_MS;
}
