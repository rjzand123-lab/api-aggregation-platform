<?php
/**
 * 反代（Qwen Code）渠道操作路由（管理员）
 *
 *   qwencode_device_start  申请设备码（PKCE），返回授权链接与 user_code
 *   qwencode_device_poll   轮询一次授权结果；成功后返回归一凭据 JSON
 *
 * code_verifier 不放在会话里：轮询可能来自另一个请求/会话，故由
 * common/qwencode-device.php 暂存到 settings 表（10 分钟自动清理）。
 *
 * 安全：全部 POST + 管理员会话 + CSRF；返回体只含凭据本身（管理员要保存的内容），
 * 不回显任何 token 片段，也不写日志。
 *
 * 关联：common/qwencode-device.php、common/qwencode-token.php、api/admin.php
 */
declare(strict_types=1);

require_once __DIR__ . '/../../common/qwencode-device.php';

/** 设备码形状校验（上游是 base64url 风格的随机串） */
function qwencode_device_code_ok(string $code): bool
{
    return (bool)preg_match('/^[A-Za-z0-9_-]{16,200}$/', $code);
}

// ---------- 申请设备码 ----------
if ($route === 'qwencode_device_start') {
    api_csrf();
    if ($method !== 'POST') {
        api_err('仅支持 POST', 405);
    }
    $b = api_body();
    // 可选：服务器出口 IP 被 Qwen 风控拦截时，借用后台配置的代理发起
    $useProxy = !empty($b['use_proxy']);
    $r = qwen_device_start($useProxy);
    if (!$r['ok']) {
        api_err((string)$r['error'], 400);
    }
    api_ok($r['data']);
}

// ---------- 轮询授权结果 ----------
if ($route === 'qwencode_device_poll') {
    api_csrf();
    if ($method !== 'POST') {
        api_err('仅支持 POST', 405);
    }
    $b = api_body();
    $deviceCode = trim((string)($b['device_code'] ?? ''));
    if (!qwencode_device_code_ok($deviceCode)) {
        api_ok(['status' => 'error', 'error' => '设备码格式不正确，请重新发起登录']);
    }
    $useProxy = !empty($b['use_proxy']);
    $r = qwen_device_poll($deviceCode, $useProxy);
    if (($r['status'] ?? '') === 'pending') {
        api_ok(['status' => 'pending'] + (!empty($r['slow_down']) ? ['slow_down' => true] : []));
    }
    if (($r['status'] ?? '') === 'ok') {
        $cred = is_array($r['credential'] ?? null) ? $r['credential'] : [];
        api_ok([
            'status'     => 'ok',
            'credential' => $cred,
            'has_refresh' => (string)($cred['refreshToken'] ?? '') !== '',
            'expires_at_ms' => (int)($cred['expiresAtMs'] ?? 0),
            'message'    => '授权成功，请把凭据 JSON 粘贴到「密钥」框保存',
        ]);
    }
    api_ok(['status' => 'error', 'error' => (string)($r['error'] ?? '授权失败，请重试')]);
}
