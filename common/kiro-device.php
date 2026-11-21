<?php
/**
 * Kiro 设备码登录（protocol=kiro 专用）
 *
 * 流程（AWS SSO OIDC，RFC 8628 变体）：
 *   1. POST /client/register 注册公共客户端（每次登录新建一个，无需预置 clientId）
 *   2. POST /device_authorization 申请 deviceCode / userCode / verificationUriComplete
 *   3. 管理员在浏览器授权，前端轮询 → POST /token 换 accessToken
 *
 * 发起与轮询是两个独立 PHP 请求，clientId/clientSecret 不共享内存，
 * 因此暂存 settings `kiro_dev_<sha1(device_code)>`，10 分钟 TTL。
 *
 * 关联：common/kiro-auth.php（凭据结构/OIDC 请求）、common/settings.php、
 *       api/admin-routes/kiro.php
 */
declare(strict_types=1);

require_once __DIR__ . '/settings.php';
require_once __DIR__ . '/kiro-auth.php';

/** settings 键：device_code 只以哈希出现，不落明文键名 */
function kiro_pending_key(string $deviceCode): string
{
    return 'kiro_dev_' . sha1($deviceCode);
}

/** 暂存待授权信息（clientId/clientSecret/region），10 分钟过期；顺手清理本前缀过期项 */
function kiro_save_pending(string $deviceCode, array $client, string $region): void
{
    setting_put(kiro_pending_key($deviceCode), (string)json_encode([
        'cid' => (string)$client['clientId'],
        'sec' => (string)$client['clientSecret'],
        'r'   => $region,
        'e'   => time() + KIRO_DEVICE_TTL,
        // 保留原始设备码：后台可离线查「哪些码还在等授权」，也便于运维用 CLI 轮询
        'dc'  => $deviceCode,
    ], JSON_UNESCAPED_SLASHES));
    try {
        $rows = db()->query("SELECT skey, svalue FROM settings WHERE LEFT(skey, 9) = 'kiro_dev_' LIMIT 100")->fetchAll();
        $del = db()->prepare('DELETE FROM settings WHERE skey = ?');
        foreach ($rows as $row) {
            $j = json_decode((string)($row['svalue'] ?? ''), true);
            if (!is_array($j) || (int)($j['e'] ?? 0) < time()) {
                $del->execute([(string)$row['skey']]);
            }
        }
    } catch (\Throwable $e) {
        // 清理失败不影响登录本身
    }
}

/** 读取待授权信息；不存在/过期返回 null（轮询是重复动作，不删除） */
function kiro_take_pending(string $deviceCode): ?array
{
    $j = json_decode(setting_get(kiro_pending_key($deviceCode), ''), true);
    if (!is_array($j) || (int)($j['e'] ?? 0) < time() || (string)($j['cid'] ?? '') === '') {
        return null;
    }
    return [
        'clientId'     => (string)$j['cid'],
        'clientSecret' => (string)($j['sec'] ?? ''),
        'region'       => (string)($j['r'] ?? KIRO_OIDC_REGION),
    ];
}

/** 删除待授权信息（授权成功 / 设备码作废） */
function kiro_forget_pending(string $deviceCode): void
{
    try {
        db()->prepare('DELETE FROM settings WHERE skey = ?')->execute([kiro_pending_key($deviceCode)]);
    } catch (\Throwable $e) {
        // 删不掉不影响本次结果
    }
}

/** 注册 OIDC 公共客户端；失败返回 null */
function kiro_register_client(bool $useProxy = false): ?array
{
    $r = kiro_http(kiro_oidc_url('/client/register'), [
        'clientName' => 'kiro-cli',
        'clientType' => 'public',
        'scopes'     => ['codewhisperer:completions', 'codewhisperer:analysis', 'codewhisperer:conversations'],
        'grantTypes' => [KIRO_DEVICE_GRANT, 'refresh_token'],
    ], $useProxy);
    if ($r['err'] !== '' || $r['http'] < 200 || $r['http'] >= 300) {
        return null;
    }
    $j = json_decode($r['body'], true);
    $id = is_array($j) ? trim((string)($j['clientId'] ?? '')) : '';
    $sec = is_array($j) ? trim((string)($j['clientSecret'] ?? '')) : '';
    return ($id !== '' && $sec !== '') ? ['clientId' => $id, 'clientSecret' => $sec] : null;
}

/**
 * 发起设备码登录：注册客户端 + 申请设备码。
 * @return array{ok:bool,error:string,data:array}
 */
function kiro_device_start(bool $useProxy = false): array
{
    $client = kiro_register_client($useProxy);
    if ($client === null) {
        return ['ok' => false, 'error' => 'AWS 客户端注册失败（检查服务器到 oidc.us-east-1.amazonaws.com 的网络/代理）', 'data' => []];
    }
    $r = kiro_http(kiro_oidc_url('/device_authorization'), [
        'clientId'     => $client['clientId'],
        'clientSecret' => $client['clientSecret'],
        'startUrl'     => KIRO_START_URL,
    ], $useProxy);
    $j = json_decode($r['body'], true);
    if ($r['err'] !== '' || !is_array($j)) {
        return ['ok' => false, 'error' => '设备码申请失败（HTTP ' . $r['http'] . '）' . ($r['err'] !== '' ? '：' . $r['err'] : ''), 'data' => []];
    }
    $dc  = trim((string)($j['deviceCode'] ?? $j['device_code'] ?? ''));
    $uc  = trim((string)($j['userCode'] ?? $j['user_code'] ?? ''));
    $vu  = trim((string)($j['verificationUri'] ?? $j['verification_uri'] ?? ''));
    $vuc = trim((string)($j['verificationUriComplete'] ?? $j['verification_uri_complete'] ?? ''));
    if ($dc === '' || $uc === '') {
        $err = trim((string)($j['error'] ?? $j['message'] ?? ''));
        return ['ok' => false, 'error' => '设备码响应缺少字段' . ($err !== '' ? '（' . $err . '）' : ''), 'data' => []];
    }
    kiro_save_pending($dc, $client, KIRO_OIDC_REGION);
    return ['ok' => true, 'error' => '', 'data' => [
        'verification_url' => $vuc !== '' ? $vuc : $vu,
        'user_code'        => $uc,
        'device_code'      => $dc,
        'expires_in'       => (int)($j['expiresIn'] ?? $j['expires_in'] ?? 600),
        'interval'         => (int)($j['interval'] ?? 1),
        'region'           => KIRO_OIDC_REGION,
    ]];
}

/**
 * 轮询一次授权结果。
 * @return array{status:string,error?:string,slow_down?:bool,credential?:array}
 */
function kiro_device_poll(string $deviceCode, bool $useProxy = false): array
{
    $p = kiro_take_pending($deviceCode);
    if ($p === null) {
        return ['status' => 'error', 'error' => '设备码已过期或不存在，请重新发起登录'];
    }
    $r = kiro_http(kiro_oidc_url('/token', $p['region']), [
        'clientId'     => $p['clientId'],
        'clientSecret' => $p['clientSecret'],
        'grantType'    => KIRO_DEVICE_GRANT,
        'deviceCode'   => $deviceCode,
        'codeVerifier' => '',
    ], $useProxy);
    $j = json_decode($r['body'], true);
    if (!is_array($j)) {
        return ['status' => 'error', 'error' => '授权服务器返回非 JSON（HTTP ' . $r['http'] . '）'];
    }
    $token = trim((string)($j['accessToken'] ?? $j['access_token'] ?? ''));
    if ($r['http'] >= 200 && $r['http'] < 300 && $token !== '') {
        kiro_forget_pending($deviceCode);
        return ['status' => 'ok', 'credential' => kiro_credential_from_token($j, $p)];
    }
    $err = trim((string)($j['error'] ?? ''));
    if ($err === 'authorization_pending') {
        return ['status' => 'pending'];
    }
    if ($err === 'slow_down') {
        return ['status' => 'pending', 'slow_down' => true];
    }
    if ($err === 'expired_token') {
        kiro_forget_pending($deviceCode);
        return ['status' => 'error', 'error' => '设备码已过期，请重新发起登录'];
    }
    if ($err === 'access_denied') {
        kiro_forget_pending($deviceCode);
        return ['status' => 'error', 'error' => '管理员在授权页拒绝了本次登录'];
    }
    $desc = trim((string)preg_replace('/\s+/', ' ', (string)($j['error_description'] ?? $j['message'] ?? '')));
    return ['status' => 'error', 'error' => '授权失败（HTTP ' . $r['http'] . ($err !== '' ? '，' . $err : '') . ($desc !== '' ? '：' . mb_substr($desc, 0, 160) : '') . '）'];
}
