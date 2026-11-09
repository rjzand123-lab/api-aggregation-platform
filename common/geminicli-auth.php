<?php
/**
 * Gemini CLI（Google Code Assist 通道）凭据结构与纯函数
 *
 * 凭据明文形状（source_keys.key_value，AES-256-GCM 密文），与桌面端
 * ~/.gemini/oauth_creds.json 一致，允许附加 project_id：
 *   {"access_token","refresh_token","expiry_date","scope","token_type","project_id"?}
 *
 * 常量照抄参考实现 justlovemaki/AIClient2API（src/auth/gemini-oauth.js、
 * src/providers/gemini/gemini-core.js）：Gemini CLI 用的是 Google 官方
 * desktop OAuth 客户端，client_id/secret 属公开的客户端常量，不是本站机密。
 *
 * 本文件只有常量与纯函数（解析/序列化/过期判定/脱敏）；网络、续期、回写见
 * common/geminicli-token.php。
 *
 * 关联：common/geminicli-token.php、common/geminicli-project.php、
 *       common/geminicli-upstream.php、common/geminicli-catalog.php
 */
declare(strict_types=1);

/** 刷新端点（google-auth-library 内部使用的同一地址） */
const GEMINI_OAUTH_TOKEN_URL = 'https://oauth2.googleapis.com/token';
/** Gemini CLI desktop OAuth 客户端（公开常量，抄自参考实现） */
const GEMINI_OAUTH_CLIENT_ID = '681255809395-oo8ft2oprdrnp9e3aqf6av3hmdib135j.apps.googleusercontent.com';
/**
 * Gemini CLI 桌面客户端的 OAuth client_secret。
 *
 * ⚠ 不写进源码：这是 Google 认定的密钥形态，GitHub push protection 会直接拒绝推送
 * （2026-11-09 实测：含该常量的提交被 github 以「repository rule violations」拒绝）。
 * 请在**未纳入 git** 的 common/config.php 里加：
 *   'gemini_cli' => ['client_secret' => 'GOCSPX-...'],
 * 新部署环境缺这段时该渠道不可用（会在 refresh 时给出明确中文提示），不影响其他渠道。
 */
function geminicli_oauth_client_secret(): string
{
    $v = $GLOBALS['config']['gemini_cli']['client_secret'] ?? '';
    return is_string($v) ? trim($v) : '';
}
/** 官方 CLI 申请的 scope（cloud-platform + userinfo.email） */
const GEMINI_OAUTH_SCOPE = 'https://www.googleapis.com/auth/cloud-platform https://www.googleapis.com/auth/userinfo.email';
/** Code Assist 平面：项目发现与推理同源 */
const GEMINI_CODE_ASSIST = 'https://cloudcode-pa.googleapis.com';
/** Code Assist 私有 API 版本（不是公开的 v1beta） */
const GEMINI_API_VERSION = 'v1internal';
/** 伪装 CLI 版本与 SDK 标识（上游按此识别客户端，须与参考实现一致） */
const GEMINI_CLI_VERSION = '0.31.0';
const GEMINI_API_CLIENT = 'google-genai-sdk/1.41.0 gl-node/v22.19.0';
/** access_token 提前续期阈值（Google 默认有效期 1h） */
const GEMINI_REFRESH_AHEAD_MS = 300000;
/** 续期并发锁 TTL（秒） */
const GEMINI_REFRESH_LOCK_TTL = 20;

/** 解析明文凭据；形状不符返回 null（不把任意文本当凭据发给上游） */
function geminicli_parse_credential(string $plain): ?array
{
    $plain = trim($plain);
    if ($plain === '' || strlen($plain) > 16384 || $plain[0] !== '{') {
        return null;
    }
    $j = json_decode($plain, true);
    if (!is_array($j)) {
        return null;
    }
    $access = trim((string)($j['access_token'] ?? $j['accessToken'] ?? ''));
    $refresh = trim((string)($j['refresh_token'] ?? $j['refreshToken'] ?? ''));
    if ($access === '' && $refresh === '') {
        return null;
    }
    return [
        'accessToken'  => $access,
        'refreshToken' => $refresh,
        'expiresAtMs'  => (int)($j['expiry_date'] ?? $j['expiresAtMs'] ?? 0),
        'scope'        => trim((string)($j['scope'] ?? GEMINI_OAUTH_SCOPE)),
        'tokenType'    => trim((string)($j['token_type'] ?? 'Bearer')),
        'projectId'    => trim((string)($j['project_id'] ?? $j['cloudaicompanionProject'] ?? '')),
    ];
}

/** 序列化凭据（写库 / 返回管理员），保持 raw oauth_creds.json 形状 */
function geminicli_serialize_credential(array $c): string
{
    $out = [
        'access_token'  => (string)($c['accessToken'] ?? ''),
        'refresh_token' => (string)($c['refreshToken'] ?? ''),
        'expiry_date'   => (int)($c['expiresAtMs'] ?? 0),
        'scope'         => (string)($c['scope'] ?? GEMINI_OAUTH_SCOPE),
        'token_type'    => (string)($c['tokenType'] ?? 'Bearer'),
    ];
    if ((string)($c['projectId'] ?? '') !== '') {
        $out['project_id'] = (string)$c['projectId'];
    }
    return (string)json_encode($out, JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE);
}

/** 距过期不足阈值即需续期；有效期未知时不盲目刷新 */
function geminicli_needs_refresh(array $cred): bool
{
    $exp = (int)($cred['expiresAtMs'] ?? 0);
    if ($exp <= 0) {
        return false;
    }
    return $exp - (int)(microtime(true) * 1000) < GEMINI_REFRESH_AHEAD_MS;
}

/** 只留前 6 位（日志/错误/回显一律用它，禁止输出完整 token） */
function geminicli_token_prefix(string $token): string
{
    return $token === '' ? '' : substr($token, 0, 6) . '…';
}

/** 把已知敏感串从文本里抹掉（上游错误体会回显 token 片段） */
function geminicli_mask(string $text, array $secrets = []): string
{
    foreach ($secrets as $s) {
        $s = (string)$s;
        if ($s !== '' && strlen($s) > 6) {
            $text = str_replace($s, substr($s, 0, 6) . '…', $text);
        }
    }
    return $text;
}
