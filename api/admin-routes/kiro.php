<?php
/**
 * 反代（Kiro）渠道操作路由（管理员）
 *
 *   kiro_device_start  注册 AWS OIDC 客户端 + 申请设备码，返回授权链接与 user_code
 *   kiro_device_poll   轮询一次授权结果；成功后返回归一凭据（含 profileArn）
 *
 * clientId/clientSecret 由 common/kiro-device.php 暂存 settings（10 分钟 TTL），
 * 因为发起与轮询是两个独立请求。授权成功后立即用 accessToken 调
 * ListAvailableProfiles 自举 profileArn，避免推理时 403。
 *
 * 安全：全部 POST + 管理员会话 + CSRF；凭据只在返回体里给管理员保存，
 * 不回显 token 片段，也不写日志。
 *
 * 关联：common/kiro-device.php、common/kiro-token.php、common/kiro-profile.php、api/admin.php
 */
declare(strict_types=1);

require_once __DIR__ . '/../../common/kiro-device.php';
require_once __DIR__ . '/../../common/kiro-profile.php';

/** 设备码形状校验（AWS 返回的是不透明串，放宽字符集；长度兜住异常输入） */
function kiro_device_code_ok(string $code): bool
{
    return (bool)preg_match('/^[A-Za-z0-9._~+\/=-]{8,1024}$/', $code);
}

// ---------- 申请设备码 ----------
if ($route === 'kiro_device_start') {
    api_csrf();
    if ($method !== 'POST') {
        api_err('仅支持 POST', 405);
    }
    $b = api_body();
    $r = kiro_device_start(!empty($b['use_proxy']));
    if (!$r['ok']) {
        api_err((string)$r['error'], 400);
    }
    api_ok($r['data']);
}

// ---------- 轮询授权结果 ----------
if ($route === 'kiro_device_poll') {
    api_csrf();
    if ($method !== 'POST') {
        api_err('仅支持 POST', 405);
    }
    $b = api_body();
    $deviceCode = trim((string)($b['device_code'] ?? ''));
    if (!kiro_device_code_ok($deviceCode)) {
        api_ok(['status' => 'error', 'error' => '设备码格式不正确，请重新发起登录']);
    }
    $r = kiro_device_poll($deviceCode, !empty($b['use_proxy']));
    $status = (string)($r['status'] ?? 'error');
    if ($status === 'pending') {
        api_ok(['status' => 'pending'] + (!empty($r['slow_down']) ? ['slow_down' => true] : []));
    }
    if ($status !== 'ok') {
        api_ok(['status' => 'error', 'error' => (string)($r['error'] ?? '授权失败，请重试')]);
    }
    $cred = is_array($r['credential'] ?? null) ? $r['credential'] : [];
    $useProxy = !empty($b['use_proxy']);
    // 授权成功后立即自举 profileArn；失败也把 token 交给管理员，但明确提示缺 profile
    $cred = kiro_ensure_profile($cred, 0, $useProxy);
    $hasProfile = (string)($cred['profileArn'] ?? '') !== '';
    api_ok([
        'status'        => 'ok',
        'credential'    => $cred,
        'has_refresh'   => (string)($cred['refreshToken'] ?? '') !== '',
        'has_profile'   => $hasProfile,
        'expires_at_ms' => (int)($cred['expiresAtMs'] ?? 0),
        'warning'       => $hasProfile ? '' : '已拿到 token，但 ListAvailableProfiles 未返回 profileArn，推理可能 403；请稍后重试或检查网络',
        'message'       => '授权成功，请把凭据 JSON 粘贴到「密钥」框保存',
    ]);
}
