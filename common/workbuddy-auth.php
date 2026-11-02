<?php
/**
 * WorkBuddy 渠道凭据与 token 生命周期（protocol=workbuddy 专用）
 *
 * 职责：
 *   1. 解析源密钥里存的 WorkBuddy 凭据（accessToken / refreshToken / uid / domain）
 *   2. 提前刷新：距过期不足 WORKBUDDY_REFRESH_AHEAD 秒时主动换新 token
 *   3. 401 兜底：上游拒绝时强制刷新一次再重试（由调用方触发）
 *   4. 刷新结果回写数据库（source_keys.key_value，AES-256-GCM 密文）
 *
 * 凭据存储格式（明文 JSON，加密后存 source_keys.key_value）：
 *   {"accessToken":"...","refreshToken":"...","uid":"...","domain":"www.codebuddy.cn","expiresAtMs":179611...}
 *
 * 关联文件：
 *   - common/workbuddy-refresh.php   token 刷新（网络 + 并发锁 + 回写）
 *   - common/workbuddy-upstream.php  请求头构造（本文件提供 token）
 *   - common/proxy-upstream.php      upstream_build_request 按 protocol 分派
 *   - common/crypt.php               key_encrypt / key_decrypt
 *
 * 安全要点：
 *   - token 只在本进程内存与数据库密文中流转，绝不写日志、不回显前端
 *   - 刷新失败不抛异常打断主流程，返回 null 由调用方按原 token 继续（可能 401）
 *   - 并发刷新用 Redis 短锁，避免多 worker 同时刷新导致 refreshToken 轮换失效
 */
declare(strict_types=1);

require_once __DIR__ . '/crypt.php';
require_once __DIR__ . '/workbuddy-refresh.php';

/** 提前刷新阈值：距过期不足该秒数即刷新（30 天有效期，提前 1 天足够） */
const WORKBUDDY_REFRESH_AHEAD = 86400;

/**
 * 解析源密钥明文为 WorkBuddy 凭据结构。
 *
 * 兼容两种输入：
 *   - 完整 JSON（推荐，含 refreshToken 才能自动续期）
 *   - 裸 accessToken 字符串（只填了 token 的简易写法，无法自动刷新）
 *
 * @return array{accessToken:string,refreshToken:string,uid:string,domain:string,expiresAtMs:int}|null
 *         解析失败返回 null
 */
function workbuddy_parse_credential(string $plain): ?array
{
    $plain = trim($plain);
    if ($plain === '') {
        return null;
    }
    // 裸 token：JWT 形如 xxx.yyy.zzz，直接当 accessToken 用
    if ($plain[0] !== '{') {
        return [
            'accessToken'   => $plain,
            'refreshToken'  => '',
            'uid'           => '',
            'domain'        => '',
            'enterpriseId'  => '',
            'expiresAtMs'   => 0,
        ];
    }
    $j = json_decode($plain, true);
    if (!is_array($j)) {
        return null;
    }
    $access = (string)($j['accessToken'] ?? '');
    if ($access === '') {
        return null;
    }
    return [
        'accessToken'  => $access,
        'refreshToken' => (string)($j['refreshToken'] ?? ''),
        'uid'          => (string)($j['uid'] ?? ''),
        'domain'       => (string)($j['domain'] ?? ''),
        // 企业版（CodeBuddy 企业号）凭据带 enterpriseId，上游据此判定租户；
        // 个人版为空，按官方约定发 X-No-Enterprise-Id 头
        'enterpriseId' => (string)($j['enterpriseId'] ?? ''),
        'expiresAtMs'  => (int)($j['expiresAtMs'] ?? 0),
    ];
}

/** 凭据序列化回 JSON（写库用） */
function workbuddy_serialize_credential(array $cred): string
{
    return (string)json_encode([
        'accessToken'  => (string)$cred['accessToken'],
        'refreshToken' => (string)$cred['refreshToken'],
        'uid'          => (string)$cred['uid'],
        'domain'       => (string)$cred['domain'],
        'enterpriseId' => (string)($cred['enterpriseId'] ?? ''),
        'expiresAtMs'  => (int)$cred['expiresAtMs'],
    ], JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE);
}

/**
 * 判断凭据是否需要在本次请求前刷新。
 *
 * 无 expiresAtMs（裸 token 或上游没给）时**不主动刷新**——无从判断，
 * 交给 401 兜底路径处理，避免每次请求都白打一次刷新接口。
 */
function workbuddy_needs_refresh(array $cred): bool
{
    if ((string)$cred['refreshToken'] === '') {
        return false; // 没有 refreshToken，刷不了
    }
    $exp = (int)$cred['expiresAtMs'];
    if ($exp <= 0) {
        return false;
    }
    return ($exp / 1000) - time() < WORKBUDDY_REFRESH_AHEAD;
}

/**
 * 取本次请求可用的 WorkBuddy 凭据（必要时先刷新）。
 *
 * @param string $plainKey   已解密的源密钥明文
 * @param int    $sourceKeyId source_keys.id（0=老库回退，不持久化）
 * @return array|null 凭据结构；解析失败返回 null
 */
function workbuddy_resolve_credential(string $plainKey, int $sourceKeyId = 0): ?array
{
    $cred = workbuddy_parse_credential($plainKey);
    if ($cred === null) {
        return null;
    }
    if (!workbuddy_needs_refresh($cred)) {
        return $cred;
    }
    $fresh = workbuddy_refresh_and_persist($cred, $sourceKeyId);
    return $fresh ?? $cred;
}

/** 上游 chat 基址：国际版与国区版是两个独立域名 */
function workbuddy_chat_base(string $domain): string
{
    $d = strtolower(trim($domain));
    // 空 domain 默认走国区：本渠道主要场景是 codebuddy.cn 账号，
    // 只有明确声明 workbuddy.ai 才切国际版（两者账号体系完全不通）。
    if (str_contains($d, 'workbuddy.ai')) {
        return 'https://www.workbuddy.ai';
    }
    return 'https://copilot.tencent.com';
}

/** 按 domain 判定区域：workbuddy.ai 系为国际版，其余（含空）为国区。
 *  与 workbuddy_chat_base / workbuddy_origin 同属区域判定，故意放在这里而不是
 *  upstream.php，因为凭据解析层（本文件）与请求头层都依赖它。 */
function workbuddy_region(string $domain): string
{
    $d = strtolower(trim($domain));
    if ($d === 'workbuddy.ai' || str_ends_with($d, '.workbuddy.ai') || $d === 'www.workbuddy.ai') {
        return 'global';
    }
    return 'cn';
}

/** Origin/Referer 基址（与 chat 基址不同：国区用 codebuddy.cn） */
function workbuddy_origin(string $domain): string
{
    $d = strtolower(trim($domain));
    if (str_contains($d, 'workbuddy.ai')) {
        return 'https://www.workbuddy.ai';
    }
    return 'https://www.codebuddy.cn';
}
