<?php
/**
 * 数据库字段加密（AES-256-GCM）
 * 用于：api_sources.api_key（上游密钥）等敏感字段
 * 密钥来源：站内密钥文件 .keys/enc.key（权限 600；站点 nginx 已对 /.keys/ 返回 404）
 *  —— 不写进源码/配置文件，只从文件读取；丢失该文件则无法解密已有密文
 *
 * 格式：v2: + base64(iv[12] + tag[16] + ciphertext)
 *
 * 【失败语义：加密 fail-closed】
 * 密钥缺失/openssl 不可用/加密失败时，key_encrypt() 一律抛 RuntimeException，
 * 绝不再「静默返回明文」——历史实现那样会把上游密钥以明文写进数据库，
 * 且事后无法区分哪条是密文、哪条是明文，等于加密层形同虚设。
 *
 * 【解密保持宽松（向后兼容）】
 * 非 v2: 前缀一律视为历史明文数据，原样返回；
 * 密文解密失败返回空串（调用方据此跳过该密钥，而不是拿密文去调上游）。
 */
declare(strict_types=1);

/** 读取站内加密密钥（首次后缓存）；返回 32 字节原始密钥，缺失时返回空串 */
function enc_key(): string
{
    static $key = null;
    if ($key === null) {
        $file = dirname(__DIR__) . '/.keys/enc.key';
        $raw  = is_file($file) ? trim((string)file_get_contents($file)) : '';
        // 32 字节密钥（raw），AES-256
        $key = $raw !== '' ? hash('sha256', $raw, true) : '';
    }
    return $key;
}

/** 加密密钥是否可用（供后台健康检查/安装向导做前置校验） */
function enc_available(): bool
{
    return enc_key() !== '' && function_exists('openssl_encrypt');
}

/**
 * 加密；成功返回 v2: 密文。
 * 任何无法加密的情况（密钥缺失、openssl 不可用、加密失败）都抛异常，
 * 由调用方转成「保存失败」的明确报错——不允许把明文写进库里。
 *
 * @throws RuntimeException 加密不可用或加密失败
 */
function key_encrypt(string $plain): string
{
    if ($plain === '') {
        return '';
    }
    $k = enc_key();
    if ($k === '') {
        // 密钥文件缺失/为空：这是部署错误，必须显式失败而非降级为明文
        throw new RuntimeException('加密密钥不可用（.keys/enc.key 缺失或为空），已拒绝以明文保存敏感字段');
    }
    if (!function_exists('openssl_encrypt')) {
        throw new RuntimeException('openssl 扩展不可用，无法加密敏感字段');
    }
    $iv  = random_bytes(12);
    $tag = '';
    $c   = openssl_encrypt($plain, 'aes-256-gcm', $k, OPENSSL_RAW_DATA, $iv, $tag);
    if ($c === false) {
        throw new RuntimeException('敏感字段加密失败（openssl_encrypt 返回 false）');
    }
    return 'v2:' . base64_encode($iv . $tag . $c);
}

/** 解密；无 v2: 前缀（旧明文）原样返回，密文解密失败返回空串 */
function key_decrypt(string $payload): string
{
    if ($payload === '') {
        return '';
    }
    if (strncmp($payload, 'v2:', 3) !== 0) {
        return $payload; // 旧明文（未加密数据），保持向后兼容
    }
    $k = enc_key();
    if ($k === '' || !function_exists('openssl_decrypt')) {
        // 密钥暂不可用时无法解密：返回空串，避免把密文当明文发给上游
        return '';
    }
    $raw = base64_decode(substr($payload, 3), true);
    // 密文长度：iv(12) + tag(16) = 28 字节以上才可能是密文
    if ($raw === false || strlen($raw) < 29) {
        return '';
    }
    $iv  = substr($raw, 0, 12);
    $tag = substr($raw, 12, 16);
    $c   = substr($raw, 28);
    $p   = openssl_decrypt($c, 'aes-256-gcm', $k, OPENSSL_RAW_DATA, $iv, $tag);
    return $p === false ? '' : $p;
}

/**
 * 客户端密钥哈希（SHA-256，加 h: 前缀标识）。
 * 库中只存哈希不存明文：拖库不泄密钥；密钥只在创建时显示一次。
 */
function key_hash(string $plain): string
{
    return 'h:' . hash('sha256', $plain);
}
