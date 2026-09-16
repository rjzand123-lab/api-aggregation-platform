<?php
/**
 * 数据库字段加密（AES-256-GCM）
 * 用于：api_sources.api_key（上游密钥）等敏感字段
 * 密钥来源：站内密钥文件 .keys/enc.key（nginx 已屏蔽该目录，权限 600）
 *  —— 不写进源码/配置文件，只从文件读取；丢失该文件则无法解密已有密文
 *
 * 格式：base64(iv[12] + tag[16] + ciphertext)
 * 兼容回退：非本格式/解密失败时原样返回（旧明文数据或环境缺失时）
 */
declare(strict_types=1);

/** 读取站内加密密钥（首次后缓存） */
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

/** 加密；密钥缺失时返回原文（环境未初始化）。密文带 v2: 前缀标识 */
function key_encrypt(string $plain): string
{
    if ($plain === '') {
        return '';
    }
    $k = enc_key();
    if ($k === '' || !function_exists('openssl_encrypt')) {
        return $plain;
    }
    $iv  = random_bytes(12);
    $tag = '';
    $c   = openssl_encrypt($plain, 'aes-256-gcm', $k, OPENSSL_RAW_DATA, $iv, $tag);
    if ($c === false) {
        return $plain;
    }
    return 'v2:' . base64_encode($iv . $tag . $c);
}

/** 解密；无 v2: 前缀（旧明文）或解密失败时原样返回 */
function key_decrypt(string $payload): string
{
    if ($payload === '') {
        return '';
    }
    if (strncmp($payload, 'v2:', 3) !== 0) {
        return $payload; // 旧明文（未加密数据）
    }
    $k = enc_key();
    if ($k === '' || !function_exists('openssl_decrypt')) {
        return $payload;
    }
    $raw = base64_decode(substr($payload, 3), true);
    // 密文长度：iv(12) + tag(16) = 28 字节以上才可能是密文
    if ($raw === false || strlen($raw) < 29) {
        return $payload;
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
