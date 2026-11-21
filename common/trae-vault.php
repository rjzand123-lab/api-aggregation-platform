<?php
/**
 * Trae 本地凭据解密（byteCrypto 信封）与凭据归一（protocol=trae 专用）
 *
 * 用户在桌面端（Trae CN IDE / 历史 SOLO）登录后，登录态以
 *   iCubeAuthInfo://icube.cloudide → "dGMF..."（base64）
 * 存在 User/globalStorage/storage.json 里。信封格式（复刻 DSH 插件
 * scripts/trae-vault.mjs 的 unseal，纯自包含算法，无设备私钥/钥匙串）：
 *
 *   blob   = HDR(6: 74 63 05 10 00 00) ‖ key32 ‖ AES-128-CBC(body)
 *   body   = SHA512(明文) ‖ 明文
 *   kdf(k) : n = SHA512(k) ‖ (WOE ⊕ VOE)  // 128 字节，n[0:64] = SHA512(n)
 *            aesKey = n[0:16], iv = n[16:32]
 *
 * 支持三种输入：
 *   1. 原始 storage.json（整份上传，自动找所有 iCubeAuthInfo 条目并解密）
 *   2. 单个 dGMF 密文串（粘贴）
 *   3. 插件已导出的 credential.json / trae.json（明文快照，直接归一）
 * 输出统一为网关所需的最小凭据结构，token 过期则由 JWT exp 判定。
 *
 * 安全：只做纯解析与内存返回，不写库、不落盘、不联网；调用方（后台路由）
 *       负责 CSRF/会话校验。凭据不做日志输出。
 *
 * 关联：common/trae-auth.php、api/admin-routes/trae.php、common/trae-upstream.php
 */
declare(strict_types=1);

require_once __DIR__ . '/trae-vault-const.php'; // TRAE_HDR / trae_mask()

/** KDF：由信封里的 key32 推 aesKey/iv（与 JS 版逐字节等价） */
function trae_kdf(string $key32): array
{
    $n = hash('sha512', $key32, true) . trae_mask();       // 64 + 64 = 128 字节
    $n = hash('sha512', $n, true) . substr($n, 64, 64);    // 前 64 覆盖成 SHA512(n)
    return [substr($n, 0, 16), substr($n, 16, 16)];        // aesKey, iv
}

/**
 * 解开一个 dGMF 密文。
 * @return string|null 明文；格式错/篡改（SHA512 校验不过）返回 null
 */
function trae_unseal(string $b64): ?string
{
    $b64 = trim($b64);
    if (!str_starts_with($b64, 'dGMF')) {
        return null;
    }
    $blob = base64_decode($b64, true);
    if (!is_string($blob) || strlen($blob) < 6 + 32 + 16) {
        return null;
    }
    if (substr($blob, 0, 6) !== call_user_func_array('pack', array_merge(['C6'], TRAE_HDR))) {
        return null;
    }
    [$aesKey, $iv] = trae_kdf(substr($blob, 6, 32));
    $plain = openssl_decrypt(substr($blob, 38), 'aes-128-cbc', $aesKey, OPENSSL_RAW_DATA, $iv);
    if ($plain === false || strlen($plain) < 64) {
        return null;
    }
    $mac = substr($plain, 0, 64);
    $text = substr($plain, 64);
    return hash_equals($mac, hash('sha512', $text, true)) ? $text : null;
}

/** JWT payload 的 exp（秒）；非法/无 exp 返回 0 */
function trae_jwt_exp(string $token): int
{
    $parts = explode('.', $token);
    if (count($parts) < 2) {
        return 0;
    }
    $j = json_decode(base64_decode(strtr($parts[1], '-_', '+/')), true);
    return is_array($j) && isset($j['exp']) ? (int)$j['exp'] : 0;
}
