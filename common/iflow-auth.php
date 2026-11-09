<?php
/**
 * iFlow（心流）凭据结构：解析 / 序列化 / 脱敏（protocol=iflow 专用）
 *
 * 凭据明文 JSON 形状（存 source_keys.key_value，AES-256-GCM 密文）：
 *   {"apiKey":"sk-...","expiresAtMs":1796...}
 * iFlow 是唯一「API Key 直填」的反代渠道：没有 OAuth 回环、没有 refresh_token，
 * 所以也接受裸 Key 字符串（管理员从控制台复制后直接粘贴），解析时包装成同一结构。
 * expiresAtMs 只用于后台展示/到期提醒，不参与续期（Key 失效只能换新 Key）。
 *
 * 本文件只做纯函数，不联网、不写库。
 * 安全：任何日志/错误文案都不得输出 Key 明文；必须引用时用 iflow_mask_key()。
 *
 * 关联：common/iflow-catalog.php、common/iflow-upstream.php、common/relay.php
 */
declare(strict_types=1);

/** 缺省对话地址（报告 3.5：标准 OpenAI 兼容，请求体原样透传） */
const IFLOW_DEFAULT_CHAT_URL = 'https://apis.iflow.cn/v1/chat/completions';
/** 模型目录地址（iflow_probe 用；该端点是否实现待真实 Key 验证） */
const IFLOW_MODELS_URL = 'https://apis.iflow.cn/v1/models';
/** 官方 CLI 身份 UA（上游按它识别客户端） */
const IFLOW_USER_AGENT = 'iFlow-Cli';

/**
 * Key 形状校验：8-4096 个非空白字符。
 * 不限定前缀（不同控制台签发格式可能不同），但要挡住空串、超长、以及会
 * 造成请求头注入的 CR/LF/空白。
 */
function iflow_key_ok(string $key): bool
{
    return (bool)preg_match('#^\S{8,4096}$#', $key);
}

/**
 * 解析明文凭据；裸 Key 自动包装。
 * @return array{apiKey:string,expiresAtMs:int}|null
 */
function iflow_parse_credential(string $plain): ?array
{
    $plain = trim($plain);
    if ($plain === '' || strlen($plain) > 8192) {
        return null;
    }
    if ($plain[0] !== '{') {
        return iflow_key_ok($plain) ? ['apiKey' => $plain, 'expiresAtMs' => 0] : null;
    }
    $j = json_decode($plain, true);
    if (!is_array($j)) {
        return null;
    }
    $key = trim((string)($j['apiKey'] ?? $j['api_key'] ?? $j['key'] ?? ''));
    if (!iflow_key_ok($key)) {
        return null;
    }
    return ['apiKey' => $key, 'expiresAtMs' => (int)($j['expiresAtMs'] ?? $j['expires_at_ms'] ?? 0)];
}

/** 序列化凭据（写库 / 返回管理员；expiresAtMs 为 0 时不落库） */
function iflow_serialize_credential(array $c): string
{
    $out = ['apiKey' => (string)($c['apiKey'] ?? '')];
    if ((int)($c['expiresAtMs'] ?? 0) > 0) {
        $out['expiresAtMs'] = (int)$c['expiresAtMs'];
    }
    return (string)json_encode($out, JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE);
}

/**
 * 日志脱敏：只保留前 4 位 + 长度，绝不输出完整 Key。
 * 例：sk-ab****（长度 48）
 */
function iflow_mask_key(string $key): string
{
    $len = strlen($key);
    if ($len === 0) {
        return '(空)';
    }
    if ($len <= 4) {
        return '****（长度 ' . $len . '）';
    }
    return substr($key, 0, 4) . '****（长度 ' . $len . '）';
}
