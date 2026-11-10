<?php
/**
 * Trae 凭据结构：解析 / 校验 / 过期判定（protocol=trae 专用）
 *
 * 凭据是网关所需的最小字段集（由 common/trae-vault.php 从 storage.json 解密
 * 或从 credential.json 归一而来），以 JSON 字符串存 source_keys.key_value（AES 密文）。
 *
 * 注意：Trae 的 token 是 JWT，**过期后不能自动续期**（官方明确不刷 jobToken），
 * 必须回桌面端重新登录并重新上传 storage.json。这里只做诚实判定，不假装能续。
 *
 * 关联：common/trae-vault.php、common/trae-upstream.php、common/trae-catalog.php
 */
declare(strict_types=1);

/** 必需字段；缺任一即视为不可用凭据 */
const TRAE_REQUIRED_FIELDS = ['token', 'gateway', 'appId'];

/**
 * 解析凭据 JSON。
 * @return array|null 合法返回数组，否则 null
 */
function trae_parse_credential_json(string $plain): ?array
{
    $j = json_decode(trim($plain), true);
    if (!is_array($j)) {
        return null;
    }
    foreach (TRAE_REQUIRED_FIELDS as $f) {
        if (trim((string)($j[$f] ?? '')) === '') {
            return null;
        }
    }
    return $j;
}

/** 凭据是否已过期（无 exp 视为未过期，交由上游判定，避免误杀） */
function trae_credential_expired(array $cred): bool
{
    $ms = (int)($cred['expiresAtMs'] ?? 0);
    return $ms > 0 && $ms < (int)(microtime(true) * 1000);
}

/**
 * 校验凭据可用性，返回可直接展示的中文错误（空串 = 可用）。
 * 用于「测试连接 / 获取模型列表」等不实际推理的路径，提前给出明确原因。
 */
function trae_credential_error(array $cred): string
{
    if (trae_credential_expired($cred)) {
        return 'Trae token 已过期（JWT exp 已过），且官方不提供自动续期：请在桌面端 Trae 重新登录，重新导出/上传 storage.json';
    }
    return '';
}

/**
 * 凭据里的网关是否落在允许主机清单内（防被篡改的凭据把网关指向内网）。
 * 两个平面都要放行：
 *   trae-api-cn.mchost.guru —— 推理网关（chat + 倍率注册表）
 *   api.trae.cn             —— 账号网关（额度/积分/签到/模型列表）
 * 只允许官方域名及其子域；私有部署不在支持范围。
 */
function trae_gateway_allowed(string $url): bool
{
    $host = strtolower((string)(parse_url($url, PHP_URL_HOST) ?? ''));
    if ($host === '') {
        return false;
    }
    foreach (['trae-api-cn.mchost.guru', 'api.trae.cn'] as $ok) {
        if ($host === $ok || str_ends_with($host, '.' . $ok)) {
            return true;
        }
    }
    return false;
}
