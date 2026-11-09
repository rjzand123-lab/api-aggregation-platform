<?php
/**
 * 反代（Qoder）渠道操作路由（管理员）
 *
 *   qoder_pat_login  PAT → jobToken 交换，返回归一后的凭据 JSON（粘贴进「密钥」框）
 *   qoder_probe      用凭据拉一次模型目录（测试连接 / 从 API 获取模型列表）
 *
 * 凭据来源与 workbuddy 路由一致：
 *   - credential：内联凭据 JSON（新增源、尚未保存）
 *   - source_id ：已保存的源 → 查库解密（编辑既有源）
 *
 * 安全：全部 POST + 管理员会话 + CSRF；PAT/token 只在内存流转，
 * 只在 pat_login 的返回体里给出凭据 JSON（这是管理员要保存的内容），不写日志。
 */
declare(strict_types=1);

require_once __DIR__ . '/../../common/relay.php';
require_once __DIR__ . '/../../common/qoder-token.php';
require_once __DIR__ . '/../../common/qoder-catalog.php';

/**
 * 从请求解析凭据明文（内联 JSON 或已保存的源密钥）。
 * @return string 凭据明文
 */
function qoder_cred_plain(array $b): string
{
    $sid = (int)($b['source_id'] ?? 0);
    if ($sid > 0) {
        $st = db()->prepare('SELECT key_value FROM source_keys WHERE source_id = ? AND enabled = 1 ORDER BY id ASC LIMIT 1');
        $st->execute([$sid]);
        $kv = $st->fetchColumn();
        if (!$kv) {
            api_err('该源没有启用的凭据，请先填写并保存', 400);
        }
        return key_decrypt((string)$kv);
    }
    $raw = $b['credential'] ?? '';
    if (is_array($raw)) {
        $raw = (string)json_encode($raw, JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE);
    }
    $raw = trim((string)$raw);
    if ($raw === '' || strlen($raw) > 4096) {
        api_err('缺少可用凭据：请先做 PAT 登录，或粘贴凭据 JSON', 400);
    }
    return $raw;
}

// ---------- PAT 登录：交换 jobToken 并返回归一凭据 ----------
if ($route === 'qoder_pat_login') {
    api_csrf();
    if ($method !== 'POST') {
        api_err('仅支持 POST', 405);
    }
    $b = api_body();
    $pat = trim((string)($b['pat'] ?? ''));
    if ($pat === '') {
        api_err('请填写 Qoder PAT（pt- 开头）', 400);
    }
    $r = qoder_exchange_pat($pat);
    if (!$r['ok']) {
        api_err((string)$r['error'], 400);
    }
    $cred = is_array($r['credential']) ? $r['credential'] : [];
    // token 只显示前 6 位（便于管理员核对，不泄露完整凭据）
    api_ok([
        'credential'    => qoder_serialize_credential($cred),
        'uid'           => (string)($cred['uid'] ?? ''),
        'token_prefix'  => substr((string)$cred['token'], 0, 6) . '…',
        'expires_at_ms' => (int)($cred['expiresAtMs'] ?? 0),
        'has_refresh'   => (string)($cred['refreshToken'] ?? '') !== '',
        'message'       => 'Qoder 凭据已生成，请粘贴到「密钥」框保存',
    ]);
}

// ---------- 拉模型目录（测试连接 / 获取模型列表） ----------
if ($route === 'qoder_probe') {
    api_csrf();
    if ($method !== 'POST') {
        api_err('仅支持 POST', 405);
    }
    $plain = qoder_cred_plain(api_body());
    $r = qoder_probe_models(['extra_headers' => '', 'use_proxy' => 0], $plain, 0);
    if (!$r['ok']) {
        api_err((string)$r['error'], 400);
    }
    api_ok([
        'count'  => (int)$r['count'],
        'models' => $r['models'],
    ]);
}
