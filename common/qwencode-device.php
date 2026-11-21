<?php
/**
 * Qwen Code 设备码登录（protocol=qwen-code 专用）
 *
 * 流程（RFC 8628 设备码 + PKCE）：
 *   1. admin 点「设备码登录」→ 本文件向 chat.qwen.ai 申请 device_code/user_code
 *   2. 管理员在浏览器打开 verification_url，输入 user_code 授权
 *   3. 前端轮询 → 本文件带着 code_verifier 去换 token
 *
 * 为什么 code_verifier 要落库：发起与轮询是两个独立 HTTP 请求，PHP-FPM
 * 之间不共享内存；报告明确要求不要放会话（轮询可能来自另一个请求/会话）。
 * 这里存 settings 表 `qwen_dev_<sha1(device_code)>`，值 {v:verifier,e:过期秒}，
 * 10 分钟后由 qwen_prune_verifiers() 清理。
 *
 * 关联：common/qwencode-token.php（qwen_http / 凭据归一）、common/settings.php
 * 安全：verifier 与 token 都不进日志；错误文案只到「失败原因」层级。
 */
declare(strict_types=1);

require_once __DIR__ . '/settings.php';
require_once __DIR__ . '/qwencode-token.php';

/** settings 键：device_code 只出现在哈希里，不落明文键名 */
function qwen_verifier_key(string $deviceCode): string
{
    return 'qwen_dev_' . sha1($deviceCode);
}

/** 清理过期的 verifier 映射（只扫本前缀，最多 200 行） */
function qwen_prune_verifiers(): void
{
    if (!db_has_table('settings')) {
        return;
    }
    try {
        $rows = db()->query("SELECT skey, svalue FROM settings WHERE LEFT(skey, 9) = 'qwen_dev_' LIMIT 200")->fetchAll();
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

/** 暂存 code_verifier（10 分钟） */
function qwen_save_verifier(string $deviceCode, string $verifier): void
{
    setting_put(
        qwen_verifier_key($deviceCode),
        (string)json_encode(['v' => $verifier, 'e' => time() + QWEN_VERIFIER_TTL], JSON_UNESCAPED_SLASHES)
    );
    qwen_prune_verifiers();
}

/** 取出 code_verifier；不存在/已过期返回空串（轮询是重复动作，不删除） */
function qwen_take_verifier(string $deviceCode): string
{
    $raw = setting_get(qwen_verifier_key($deviceCode), '');
    $j = json_decode($raw, true);
    if (!is_array($j) || (int)($j['e'] ?? 0) < time()) {
        return '';
    }
    return (string)($j['v'] ?? '');
}

/** 删除映射（授权成功 / 设备码作废后） */
function qwen_forget_verifier(string $deviceCode): void
{
    if (!db_has_table('settings')) {
        return;
    }
    try {
        db()->prepare('DELETE FROM settings WHERE skey = ?')->execute([qwen_verifier_key($deviceCode)]);
    } catch (\Throwable $e) {
        // 删不掉不影响本次结果
    }
}

/**
 * 发起设备码登录。
 * @return array{ok:bool,error:string,data:array}
 */
function qwen_device_start(bool $useProxy = false): array
{
    $pkce = qwen_pkce_pair();
    $r = qwen_http(QWEN_DEVICE_CODE_URL, [
        'client_id'             => QWEN_CLIENT_ID,
        'scope'                 => QWEN_SCOPE,
        'code_challenge'        => $pkce['challenge'],
        'code_challenge_method' => 'S256',
    ], $useProxy);
    if ($r['err'] !== '') {
        return ['ok' => false, 'error' => '连不上 Qwen 授权服务器：' . $r['err'], 'data' => []];
    }
    $j = json_decode($r['body'], true);
    if (!is_array($j)) {
        // 阿里云 WAF 对陌生 IP 会返回 HTML 拦截页（405），此时不是协议错误
        return ['ok' => false, 'error' => '上游返回非 JSON（HTTP ' . $r['http'] . '，可能被 Qwen 风控拦截，请稍后重试或改用代理）', 'data' => []];
    }
    $dc = trim((string)($j['device_code'] ?? ''));
    $uc = trim((string)($j['user_code'] ?? ''));
    $vu = trim((string)($j['verification_uri'] ?? $j['verification_url'] ?? ''));
    if ($dc === '' || $uc === '' || $vu === '') {
        $err = trim((string)($j['error'] ?? ''));
        return ['ok' => false, 'error' => '设备码响应缺少必需字段' . ($err !== '' ? '（' . $err . '）' : ''), 'data' => []];
    }
    qwen_save_verifier($dc, $pkce['verifier']);
    return ['ok' => true, 'error' => '', 'data' => [
        'verification_url'          => $vu,
        'verification_uri_complete' => trim((string)($j['verification_uri_complete'] ?? '')),
        'user_code'                 => $uc,
        'device_code'               => $dc,
        'expires_in'                => (int)($j['expires_in'] ?? 900),
        'interval'                  => (int)($j['interval'] ?? 5),
    ]];
}

/**
 * 轮询一次授权结果。
 * @return array{status:string,error?:string,slow_down?:bool,credential?:array}
 */
function qwen_device_poll(string $deviceCode, bool $useProxy = false): array
{
    $verifier = qwen_take_verifier($deviceCode);
    if ($verifier === '') {
        return ['status' => 'error', 'error' => '设备码已过期或不存在，请重新发起登录'];
    }
    $r = qwen_http(QWEN_TOKEN_URL, [
        'grant_type'    => QWEN_DEVICE_GRANT,
        'client_id'     => QWEN_CLIENT_ID,
        'device_code'   => $deviceCode,
        'code_verifier' => $verifier,
    ], $useProxy);
    if ($r['err'] !== '') {
        return ['status' => 'error', 'error' => '连不上 Qwen 授权服务器：' . $r['err']];
    }
    $j = json_decode($r['body'], true);
    if (!is_array($j)) {
        return ['status' => 'error', 'error' => '上游返回非 JSON（HTTP ' . $r['http'] . '，可能被 Qwen 风控拦截，请稍后重试或改用代理）'];
    }
    $token = trim((string)($j['access_token'] ?? ''));
    if ($r['http'] >= 200 && $r['http'] < 300 && $token !== '') {
        qwen_forget_verifier($deviceCode);
        return ['status' => 'ok', 'credential' => qwen_credential_from_token($j)];
    }
    $err = trim((string)($j['error'] ?? ''));
    if ($err === 'authorization_pending') {
        return ['status' => 'pending'];
    }
    if ($err === 'slow_down') {
        return ['status' => 'pending', 'slow_down' => true];
    }
    if ($err === 'expired_token') {
        qwen_forget_verifier($deviceCode);
        return ['status' => 'error', 'error' => '设备码已过期，请重新发起登录'];
    }
    if ($err === 'access_denied') {
        qwen_forget_verifier($deviceCode);
        return ['status' => 'error', 'error' => '管理员在授权页拒绝了本次登录'];
    }
    $desc = trim((string)preg_replace('/\s+/', ' ', (string)($j['error_description'] ?? '')));
    if (mb_strlen($desc) > 160) {
        $desc = mb_substr($desc, 0, 160) . '…';
    }
    return ['status' => 'error', 'error' => '授权失败（HTTP ' . $r['http'] . ($err !== '' ? '，' . $err : '') . ($desc !== '' ? '：' . $desc : '') . '）'];
}
