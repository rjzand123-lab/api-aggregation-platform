<?php
/**
 * Qoder（阿里 Qoder CN）COSY 请求签名与请求体编码
 *
 * 职责：
 *   1. 生成 COSY 鉴权头（Authorization: Bearer COSY.<payload>.<sig> + 一整套 Cosy-*）
 *   2. Encode=1 请求体编码（Qoder 自定义 base64 字母表 + 三段块旋转）
 *   3. UUID v4 / 机器平台串等纯函数
 *
 * 协议来源：DSH 插件 dsh-workbuddy-trae-qoder-connect 的
 * lib/providers/qoder/index.js（buildCosyHeaders / qoderEncodeBody，实测可用）。
 * 签名串为 md5(payloadB64 + "\n" + cosyKey + "\n" + ts + "\n" + body + "\n" + sigPath)，
 * sigPath = pathname 去掉前导 /algo，**不含 query**（错了会 401，不是 404）。
 *
 * 关联文件：
 *   - common/qoder-auth.php   提供 token / uid / machineId
 *   - common/qoder-upstream.php 组装请求并调用本文件的签名
 *   - common/qoder-catalog.php  拉模型目录时同样用 COSY 头
 *
 * 安全：本文件只做纯计算，token 仅在内存中参与加密，不写日志。
 */
declare(strict_types=1);

/** COSY 内置 RSA 公钥（公开材料，来自官方客户端；用于加密临时 AES key） */
const QODER_RSA_PUBLIC_KEY = "-----BEGIN PUBLIC KEY-----\n"
    . "MIGfMA0GCSqGSIb3DQEBAQUAA4GNADCBiQKBgQDA8iMH5c02LilrsERw9t6Pv5Nc\n"
    . "4k6Pz1EaDicBMpdpxKduSZu5OANqUq8er4GM95omAGIOPOh+Nx0spthYA2BqGz+l\n"
    . "6HRkPJ7S236FZz73In/KVuLnwI8JJ2CbuJap8kvheCCZpmAWpb/cPx/3Vr/J6I17\n"
    . "XcW+ML9FoCI6AOvOzwIDAQAB\n"
    . "-----END PUBLIC KEY-----";

/** 推理平面网关（COSY 签名 + Encode=1） */
const QODER_GATEWAY = 'https://gateway.qoder.com.cn';
/** OpenAPI 平面（PAT 交换 / token 刷新 / userinfo） */
const QODER_OPENAPI = 'https://openapi.qoder.com.cn';
/** 网关平面的 Cosy-Version（落后会被裁剪模型列表） */
const QODER_COSY_VERSION = '1.1.38';
/** OpenAPI 平面的版本线（与网关不同） */
const QODER_OPENAPI_VERSION = '1.0.1';
/** 网关平面客户端类型 */
const QODER_COSY_CLIENT_TYPE = '5';
/** OpenAPI 平面客户端类型（PAT 交换用 5，额度/活动用 10） */
const QODER_OPENAPI_CLIENT_TYPE = '5';
const QODER_COSY_DATA_POLICY = 'disagree';
/** 对话路径（含固定 query） */
const QODER_CHAT_PATH = '/algo/api/v2/service/pro/sse/agent_chat_generation?FetchKeys=llm_model_result&AgentId=agent_common&Encode=1';
/** 模型目录路径 */
const QODER_MODEL_PATH = '/algo/api/v2/model/list?Encode=1';
/** 会话类型 */
const QODER_SESSION_TYPE = 'qoderclicn';

/** Encode=1 自定义 base64 字母表（第 i 个字符替代标准 base64 的第 i 个字符） */
const QODER_ENC_ALPHABET = '_doRTgHZBKcGVjlvpC,@aFSx#DPuNJme&i*MzLOEn)sUrthbf%Y^w.(kIQyXqWA!';
const QODER_STD_ALPHABET = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/';

/** 生成 RFC4122 v4 UUID（COSY 的 requestId / machineId / aesKey 都用它） */
function qoder_uuid4(): string
{
    $b = random_bytes(16);
    $b[6] = chr((ord($b[6]) & 0x0f) | 0x40);
    $b[8] = chr((ord($b[8]) & 0x3f) | 0x80);
    return vsprintf('%s%s-%s-%s-%s-%s%s%s', str_split(bin2hex($b), 4));
}

/** 签名路径：pathname 去掉前导 /algo，不含 query */
function qoder_sig_path(string $url): string
{
    $p = (string)(parse_url($url, PHP_URL_PATH) ?? '');
    return str_starts_with($p, '/algo') ? substr($p, 5) : $p;
}

/** 机器平台串（SDK 按 arch/os 拼，照抄） */
function qoder_machine_os(): string
{
    $arm = str_contains(strtolower((string)php_uname('m')), 'aarch64')
        || str_contains(strtolower((string)php_uname('m')), 'arm64');
    return match (PHP_OS_FAMILY) {
        'Windows' => $arm ? 'aarch64_windows' : 'x86_64_windows',
        'Darwin'  => $arm ? 'aarch64_darwin' : 'x86_64_darwin',
        default   => $arm ? 'aarch64_linux' : 'x86_64_linux',
    };
}

/**
 * Encode=1 请求体编码：标准 base64 → 字母表重映射 → 三段块旋转。
 * 返回值直接作为请求体字节（参与签名与 Bodyhash）。
 */
function qoder_encode_body(string $plain): string
{
    $std = base64_encode($plain);
    $n = strlen($std);
    $a = intdiv($n, 3);
    $map = [];
    for ($i = 0; $i < 64; $i++) {
        $map[QODER_STD_ALPHABET[$i]] = QODER_ENC_ALPHABET[$i];
    }
    $map['='] = '$';
    $out = '';
    for ($i = $n - $a; $i < $n; $i++) {
        $out .= $map[$std[$i]];
    }
    for ($i = $a; $i < $n - $a; $i++) {
        $out .= $map[$std[$i]];
    }
    for ($i = 0; $i < $a; $i++) {
        $out .= $map[$std[$i]];
    }
    return $out;
}

/**
 * 加密身份块：AES-128-CBC(userInfo) + RSA(aesKey)。
 *
 * @return array{info:string,cosyKey:string} info 为 base64 密文
 */
function qoder_encrypt_identity(string $uid, string $token): array
{
    // 临时 AES key：uuid 去横线取前 16 字符，同时作为 key 与 iv（与官方客户端一致）
    $aesKey = substr(str_replace('-', '', qoder_uuid4()), 0, 16);
    $userInfo = (string)json_encode([
        'uid'                  => $uid,
        'security_oauth_token' => $token,
        'name'                 => '',
        'aid'                  => '',
        'email'                => '',
    ], JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE);
    $infoRaw = openssl_encrypt($userInfo, 'aes-128-cbc', $aesKey, OPENSSL_RAW_DATA, $aesKey);
    if ($infoRaw === false) {
        throw new RuntimeException('qoder 签名加密失败');
    }
    $enc = '';
    if (!openssl_public_encrypt($aesKey, $enc, QODER_RSA_PUBLIC_KEY, OPENSSL_PKCS1_PADDING)) {
        throw new RuntimeException('qoder 公钥加密失败');
    }
    return ['info' => base64_encode($infoRaw), 'cosyKey' => base64_encode($enc)];
}

/**
 * 构造 COSY 鉴权头。
 *
 * @param string|null $body 最终要发出去的字节（已 Encode 的那份；GET 传 null）
 * @param array       $cred 凭据结构（token / uid / machineId）
 * @return array<string,string> 头名 => 值
 */
function qoder_cosy_headers(?string $body, string $url, array $cred): array
{
    $uid   = trim((string)($cred['uid'] ?? ''));
    $token = trim((string)($cred['token'] ?? ''));
    if ($uid === '' || $token === '') {
        throw new RuntimeException('qoder 凭据缺少 uid/token');
    }
    $id = qoder_encrypt_identity($uid, $token);
    $ts = (string)time();
    $payloadB64 = base64_encode((string)json_encode([
        'version'     => 'v1',
        'requestId'   => qoder_uuid4(),
        'info'        => $id['info'],
        'cosyVersion' => QODER_COSY_VERSION,
        'ideVersion'  => '',
    ]));
    $cosyKey = $id['cosyKey'];
    $bodyBytes = $body ?? '';
    $sigPath = qoder_sig_path($url);
    $sig = md5($payloadB64 . "\n" . $cosyKey . "\n" . $ts . "\n" . $bodyBytes . "\n" . $sigPath);
    $machineId = trim((string)($cred['machineId'] ?? ''));
    if ($machineId === '') {
        $machineId = qoder_uuid4();
    }
    return [
        'Authorization'          => 'Bearer COSY.' . $payloadB64 . '.' . $sig,
        'Cosy-Key'               => $cosyKey,
        'Cosy-User'              => $uid,
        'Cosy-Date'              => $ts,
        'Cosy-Version'           => QODER_COSY_VERSION,
        'Cosy-Machineid'         => $machineId,
        'Cosy-Machinetoken'      => $machineId,
        'Cosy-Machinetype'       => '5',
        'Cosy-Machineos'         => qoder_machine_os(),
        'Cosy-Clienttype'        => QODER_COSY_CLIENT_TYPE,
        'Cosy-Clientip'          => '127.0.0.1',
        'Cosy-Bodyhash'          => md5($bodyBytes),
        'Cosy-Bodylength'        => (string)strlen($bodyBytes),
        'Cosy-Sigpath'           => $sigPath,
        'Cosy-Data-Policy'       => QODER_COSY_DATA_POLICY,
        'Cosy-Organization-Id'   => '',
        'Cosy-Organization-Tags' => '',
        'Login-Version'          => 'v2',
        'X-Request-Id'           => qoder_uuid4(),
    ];
}

/** 把 头名=>值 转成 cURL 用的 "Header: value" 列表 */
function qoder_headers_list(array $headers): array
{
    $out = [];
    foreach ($headers as $k => $v) {
        $out[] = $k . ': ' . $v;
    }
    return $out;
}
