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

/**
 * 从「一份输入」提取 Trae 会话明文对象。
 * @return array{session:array,deviceId:string,source:string}|null
 */
function trae_extract_session(string $raw): ?array
{
    $raw = trim($raw);
    if ($raw === '') {
        return null;
    }
    // 情况 A：单个 dGMF 密文串
    if (str_starts_with($raw, 'dGMF')) {
        $plain = trae_unseal($raw);
        $j = $plain !== null ? json_decode($plain, true) : null;
        return is_array($j) ? ['session' => $j, 'deviceId' => '', 'source' => 'envelope'] : null;
    }
    $doc = json_decode($raw, true);
    if (!is_array($doc)) {
        return null;
    }
    // 情况 B：storage.json —— 设备号藏在键名 iCubeAuthInfo://icube-dc:<id> 里，
    // 且不一定排在会话条目之前，必须先扫完整份再返回，否则会漏掉 deviceId。
    $deviceId = '';
    $session = null;
    foreach ($doc as $k => $v) {
        $key = (string)$k;
        if (preg_match('#^iCubeAuthInfo://icube-dc:(.+)$#', $key, $m) === 1) {
            $deviceId = trim($m[1]);
        }
        if ($session !== null || !is_string($v) || !str_starts_with($v, 'dGMF')) {
            continue;
        }
        $plain = trae_unseal($v);
        $j = $plain !== null ? json_decode($plain, true) : null;
        if (is_array($j) && isset($j['token']) && (string)$j['token'] !== '') {
            $session = $j;
        }
    }
    return $session !== null
        ? ['session' => $session, 'deviceId' => $deviceId, 'source' => 'storage.json']
        : null;
}

/** 网关所需的最小凭据（缺省值取自 Trae CN IDE 3.4.2 实测常量） */
function trae_default_credential(): array
{
    return [
        'gateway'        => 'https://trae-api-cn.mchost.guru',
        'appId'          => '6eefa01c-1036-4c7e-9ca5-d891f63bfcd8',
        'appVersionCode' => 1238630385922,
        'function'       => 'solo_agent',
    ];
}

/**
 * 把任意输入归一成网关凭据。
 * 支持：storage.json / dGMF 串 / 已导出的 credential.json（formatVersion 2 或扁平结构）
 * @return array{ok:bool,credential?:array,error?:string,expiredAt?:int,userId?:string,username?:string,source?:string}
 */
function trae_parse_credential(string $raw): array
{
    $raw = trim($raw);
    if ($raw === '') {
        return ['ok' => false, 'error' => '内容为空：请上传 storage.json 或粘贴凭据 JSON'];
    }
    if (strlen($raw) > 8 * 1024 * 1024) {
        return ['ok' => false, 'error' => '文件过大（上限 8MB）'];
    }

    $doc = json_decode($raw, true);
    $session = null;
    $deviceId = '';
    $source = '';
    if (is_array($doc) && isset($doc['token']) && (string)$doc['token'] !== '') {
        // 情况 C：已导出/手工粘贴的明文凭据快照
        $session = $doc;
        $deviceId = (string)($doc['deviceId'] ?? '');
        $source = 'credential.json';
    } else {
        $ex = trae_extract_session($raw);
        if ($ex === null) {
            return ['ok' => false, 'error' => '未找到可用的 Trae 登录态：请上传桌面端的 storage.json（含 iCubeAuthInfo 条目），或粘贴已导出的 credential.json'];
        }
        $session = $ex['session'];
        $deviceId = $ex['deviceId'];
        $source = $ex['source'];
    }

    $token = trim((string)($session['token'] ?? ''));
    if ($token === '') {
        return ['ok' => false, 'error' => '解密结果里没有 token（该账号可能未登录）'];
    }
    $d = trae_default_credential();
    $cred = [
        'formatVersion'  => 2,
        'product'        => (string)($session['product'] ?? 'cn'),
        'gateway'        => trim((string)($session['gateway'] ?? $d['gateway'])),
        'appId'          => trim((string)($session['appId'] ?? $d['appId'])),
        'appVersionCode' => (int)($session['appVersionCode'] ?? $d['appVersionCode']),
        'function'       => trim((string)($session['defaultFunction'] ?? $session['function'] ?? $d['function'])),
        'token'          => $token,
        'refreshToken'   => (string)($session['refreshToken'] ?? ''),
        'deviceId'       => $deviceId !== '' ? $deviceId : (string)($session['deviceId'] ?? ''),
        'userId'         => (string)($session['userId'] ?? ''),
        'exportedAt'     => (string)($session['exportedAt'] ?? ''),
    ];
    // token 过期：优先凭据里显式 expiredAt（ISO），否则解 JWT exp
    $exp = trae_jwt_exp($token);
    $explicit = trim((string)($session['expiredAt'] ?? ''));
    if ($explicit !== '' && ($t = strtotime($explicit)) !== false) {
        $exp = $t;
    }
    $cred['expiresAtMs'] = $exp > 0 ? $exp * 1000 : 0;
    return [
        'ok'         => true,
        'credential' => $cred,
        'expiredAt'  => $exp,
        'expired'    => $exp > 0 && $exp < time(),
        'userId'     => $cred['userId'],
        'username'   => (string)($session['account']['username'] ?? ''),
        'source'     => $source,
    ];
}
