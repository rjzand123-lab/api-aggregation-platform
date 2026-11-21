<?php
/**
 * Trae 凭据归一（protocol=trae 专用）
 *
 * 从 common/trae-vault.php 拆出：会话明文提取与「任意输入 → 网关最小凭据」
 * 的归一逻辑。解密原语（trae_unseal / trae_jwt_exp）仍在 trae-vault.php。
 *
 * 输入支持三种：storage.json 整份 / 单个 dGMF 密文 / 已导出的 credential.json。
 *
 * 关联：common/trae-vault.php、api/admin-routes/trae.php
 */
declare(strict_types=1);

require_once __DIR__ . '/trae-vault.php';

/**
 * 从「一份输入」提取 Trae 会话明文对象。
 * @return array{session:array,deviceId:string,source:string}|null
 */
function trae_extract_session(string $raw): ?array
{
    $raw = trim($raw);
    if ($raw === '') {
        return null;
    }
    // 情况 A：单个 dGMF 密文串
    if (str_starts_with($raw, 'dGMF')) {
        $plain = trae_unseal($raw);
        $j = $plain !== null ? json_decode($plain, true) : null;
        return is_array($j) ? ['session' => $j, 'deviceId' => '', 'source' => 'envelope'] : null;
    }
    $doc = json_decode($raw, true);
    if (!is_array($doc)) {
        return null;
    }
    // 情况 B：storage.json —— 设备号藏在键名 iCubeAuthInfo://icube-dc:<id> 里，
    // 且不一定排在会话条目之前，必须先扫完整份再返回，否则会漏掉 deviceId。
    $deviceId = '';
    $session = null;
    foreach ($doc as $k => $v) {
        $key = (string)$k;
        if (preg_match('#^iCubeAuthInfo://icube-dc:(.+)$#', $key, $m) === 1) {
            $deviceId = trim($m[1]);
        }
        if ($session !== null || !is_string($v) || !str_starts_with($v, 'dGMF')) {
            continue;
        }
        $plain = trae_unseal($v);
        $j = $plain !== null ? json_decode($plain, true) : null;
        if (is_array($j) && isset($j['token']) && (string)$j['token'] !== '') {
            $session = $j;
        }
    }
    return $session !== null
        ? ['session' => $session, 'deviceId' => $deviceId, 'source' => 'storage.json']
        : null;
}

/** 网关所需的最小凭据（缺省值取自 Trae CN IDE 3.4.2 实测常量） */
function trae_default_credential(): array
{
    return [
        'gateway'        => 'https://trae-api-cn.mchost.guru',
        'accountBase'    => 'https://api.trae.cn',   // 额度/积分/签到打这里
        'appId'          => '6eefa01c-1036-4c7e-9ca5-d891f63bfcd8',
        'appVersionCode' => 1238630385922,
        'function'       => 'solo_agent',
        'reqSource'      => 1,                        // CN=1 / SOLO=2（签到写接口校验）
    ];
}

/**
 * 把任意输入归一成网关凭据。
 * 支持：storage.json / dGMF 串 / 已导出的 credential.json（formatVersion 2 或扁平结构）
 * @return array{ok:bool,credential?:array,error?:string,expiredAt?:int,userId?:string,username?:string,source?:string}
 */
function trae_parse_credential(string $raw): array
{
    $raw = trim($raw);
    if ($raw === '') {
        return ['ok' => false, 'error' => '内容为空：请上传 storage.json 或粘贴凭据 JSON'];
    }
    if (strlen($raw) > 8 * 1024 * 1024) {
        return ['ok' => false, 'error' => '文件过大（上限 8MB）'];
    }

    $doc = json_decode($raw, true);
    $session = null;
    $deviceId = '';
    $source = '';
    if (is_array($doc) && isset($doc['token']) && (string)$doc['token'] !== '') {
        // 情况 C：已导出/手工粘贴的明文凭据快照
        $session = $doc;
        $deviceId = (string)($doc['deviceId'] ?? '');
        $source = 'credential.json';
    } else {
        $ex = trae_extract_session($raw);
        if ($ex === null) {
            return ['ok' => false, 'error' => '未找到可用的 Trae 登录态：请上传桌面端的 storage.json（含 iCubeAuthInfo 条目），或粘贴已导出的 credential.json'];
        }
        $session = $ex['session'];
        $deviceId = $ex['deviceId'];
        $source = $ex['source'];
    }

    $token = trim((string)($session['token'] ?? ''));
    if ($token === '') {
        return ['ok' => false, 'error' => '解密结果里没有 token（该账号可能未登录）'];
    }
    $d = trae_default_credential();
    $product = (string)($session['product'] ?? 'cn');
    // 账号名（storage.json 会话里的 account.username）：只用于后台「账号凭据」行
    // 显示身份，便于区分多个账号；老凭据没有该字段时界面回退到 userId。
    $accountInfo = is_array($session['account'] ?? null) ? $session['account'] : [];
    $cred = [
        'formatVersion'  => 2,
        'product'        => $product,
        'gateway'        => trim((string)($session['gateway'] ?? $d['gateway'])),
        'accountBase'    => trim((string)($session['accountBase'] ?? $session['host'] ?? $d['accountBase'])),
        'appId'          => trim((string)($session['appId'] ?? $d['appId'])),
        'appVersionCode' => (int)($session['appVersionCode'] ?? $d['appVersionCode']),
        'function'       => trim((string)($session['defaultFunction'] ?? $session['function'] ?? $d['function'])),
        'token'          => $token,
        'refreshToken'   => (string)($session['refreshToken'] ?? ''),
        'deviceId'       => $deviceId !== '' ? $deviceId : (string)($session['deviceId'] ?? ''),
        'userId'         => (string)($session['userId'] ?? ''),
        'username'       => trim((string)($session['username'] ?? $accountInfo['username'] ?? '')),
        'exportedAt'     => (string)($session['exportedAt'] ?? ''),
        // CN=1 / SOLO=2：签到写接口会校验，缺失回 9004
        'reqSource'      => (int)($session['reqSource'] ?? ($product === 'solo' ? 2 : 1)),
    ];
    // token 过期：优先凭据里显式 expiredAt（ISO），否则解 JWT exp
    $exp = trae_jwt_exp($token);
    $explicit = trim((string)($session['expiredAt'] ?? ''));
    if ($explicit !== '' && ($t = strtotime($explicit)) !== false) {
        $exp = $t;
    }
    $cred['expiresAtMs'] = $exp > 0 ? $exp * 1000 : 0;
    return [
        'ok'         => true,
        'credential' => $cred,
        'expiredAt'  => $exp,
        'expired'    => $exp > 0 && $exp < time(),
        'userId'     => $cred['userId'],
        'username'   => (string)($session['account']['username'] ?? ''),
        'source'     => $source,
    ];
}
