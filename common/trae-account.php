<?php
/**
 * Trae 额度（剩余积分）与每日签到（protocol=trae 专用）
 *
 * 账号网关是凭据里的 accountBase（默认 https://api.trae.cn），三个端点都是 POST：
 *   额度   /trae/api/v2/pay/ide_user_ent_usage
 *   签到态 /trae/api/v2/ug/checkin_credits/status
 *   签到   /trae/api/v2/ug/checkin_credits/claim
 *
 * 上游只给「已消耗 / 总额」与消耗比例，剩余要自己相减（实测无 remain 字段）。
 * 写接口（claim）会校验 x-device-id，缺失回 9004「order parameters are incorrect」——
 * 那句文案指不到真正原因，所以这里提前给出可执行提示。
 *
 * 关联：common/trae-auth.php（凭据校验）、api/admin-routes/trae.php
 */
declare(strict_types=1);

require_once __DIR__ . '/trae-auth.php';

/**
 * 账号网关基准地址：优先凭据里的 accountBase，缺失（旧版凭据/手工粘贴）回落官方默认。
 * 旧凭据没有 accountBase 字段，若不回落会被安全校验拒绝，表现为「积分查询失败」。
 */
function trae_account_base(array $cred): string
{
    $base = rtrim(trim((string)($cred['accountBase'] ?? '')), '/');
    return $base !== '' ? $base : 'https://api.trae.cn';
}

/** 账号网关 POST（失败抛异常，由路由层转成 400 文案） */
function trae_account_post(array $cred, string $path, string $label): array
{
    $base = trae_account_base($cred);
    if (!trae_gateway_allowed($base)) {
        throw new RuntimeException('Trae 凭据里的账号网关不是官方域名，已拒绝（安全策略）');
    }
    $token = (string)($cred['token'] ?? '');
    $headers = [
        'Content-Type: application/json',
        'Accept: application/json',
        'Authorization: Cloud-IDE-JWT ' . $token,
        'x-ide-token: ' . $token,
    ];
    // 设备号按账号派生（一台设备一个账号，见 trae_device_id / common/relay-device.php）
    $deviceId = trae_device_id($cred);
    if ($deviceId !== '') {
        $headers[] = 'x-device-id: ' . $deviceId;
    }
    // req_source：CN=1 / SOLO=2。旧凭据没有该字段时按 product 推导，避免签到写接口回 9004
    $reqSource = (int)($cred['reqSource'] ?? ((($cred['product'] ?? 'cn') === 'solo') ? 2 : 1));
    $body = (string)json_encode(['req_source' => $reqSource], JSON_UNESCAPED_UNICODE);
    $ch = curl_init($base . $path);
    curl_setopt_array($ch, [
        CURLOPT_RETURNTRANSFER => true,
        CURLOPT_CONNECTTIMEOUT => 5,
        CURLOPT_TIMEOUT        => 20,
        CURLOPT_POST           => true,
        CURLOPT_POSTFIELDS     => $body,
        CURLOPT_HTTPHEADER     => $headers,
        CURLOPT_FOLLOWLOCATION => false,
    ]);
    $raw = curl_exec($ch);
    $http = (int)curl_getinfo($ch, CURLINFO_RESPONSE_CODE);
    $err = (string)curl_error($ch);
    if ($err !== '') {
        throw new RuntimeException($label . ' 连不上 ' . $base . '：' . $err);
    }
    if ($http < 200 || $http >= 300) {
        throw new RuntimeException($label . ' 返回 HTTP ' . $http . '（token 可能已过期，请重新上传凭据）');
    }
    $doc = json_decode(is_string($raw) ? $raw : '', true);
    if (!is_array($doc)) {
        throw new RuntimeException($label . ' 返回的不是 JSON');
    }
    return $doc;
}

/** 数字宽容读取：非有限数/负数一律当缺失 */
function trae_num(mixed $v): ?float
{
    if (is_int($v) || is_float($v)) {
        return is_finite((float)$v) && (float)$v >= 0 ? (float)$v : null;
    }
    if (is_string($v) && trim($v) !== '' && is_numeric(trim($v))) {
        $f = (float)trim($v);
        return is_finite($f) && $f >= 0 ? $f : null;
    }
    return null;
}

/**
 * 查询剩余积分/额度。
 * @return array{total:?float,consumed:?float,remain:?float,ratio:?float,isCreditsBilling:bool,unlimited:bool,message:string}
 */
function trae_fetch_credits(array $cred): array
{
    $doc = trae_account_post($cred, '/trae/api/v2/pay/ide_user_ent_usage', '额度');
    $summary = is_array($doc['usage_summary'] ?? null) ? $doc['usage_summary'] : [];
    $total = trae_num($summary['total_amount'] ?? null);
    $consumed = trae_num($summary['consumed_amount'] ?? null);
    if ($total === null && $consumed === null) {
        throw new RuntimeException('额度接口没有返回 usage_summary（该账号可能未开通额度计费）');
    }
    // 相减会带浮点毛刺，收敛到 2 位（上游本就是两位小数）
    $remain = ($total !== null && $consumed !== null)
        ? max(0.0, round(($total - $consumed) * 100) / 100)
        : null;
    $msg = '剩余 ' . ($remain === null ? '未知' : $remain)
        . ($total !== null ? ' / 总额 ' . $total : '')
        . ($consumed !== null ? '，已用 ' . $consumed : '');
    return [
        'total'           => $total,
        'consumed'        => $consumed,
        'remain'          => $remain,
        'ratio'           => trae_num($summary['consumption_ratio'] ?? null),
        'isCreditsBilling' => ($doc['is_credits_billing'] ?? false) === true,
        'unlimited'       => false,
        'message'         => $msg,
    ];
}

/** 签到状态 */
function trae_checkin_status(array $cred): array
{
    $doc = trae_account_post($cred, '/trae/api/v2/ug/checkin_credits/status', '签到状态');
    $code = is_int($doc['code'] ?? null) ? $doc['code'] : null;
    // 上游对失效 token 可能回 HTTP 200 + 业务码（如 1001），若不拦会把「鉴权失败」
    // 误显示成「签到未开放」，排查会被带偏，所以非 0 一律当失败。
    if ($code !== null && $code !== 0) {
        $msg = is_string($doc['message'] ?? null) && $doc['message'] !== ''
            ? (string)$doc['message']
            : ('业务码 ' . $code);
        throw new RuntimeException('签到状态查询失败：' . $msg . '（token 可能已过期，请重新上传凭据）');
    }
    return [
        'enable'      => ($doc['enable'] ?? false) === true,
        'checkedIn'   => ($doc['checked_in'] ?? false) === true,
        'didCheckedIn' => ($doc['did_checked_in'] ?? false) === true,
        'credits'     => trae_num($doc['credits'] ?? null),
        'extraCredits' => trae_num($doc['extra_credits'] ?? null),
        'code'        => $code,
    ];
}

/**
 * 领取当日签到。
 * 先读状态是为了区分「刚领到」与「今天已领过」（claim 只回 code/message）。
 * @return array{state:string,message:string,checkin?:array}
 */
function trae_claim_checkin(array $cred): array
{
    if (trae_device_id($cred) === '') {
        return [
            'state'   => 'failed',
            'message' => '凭据里没有设备号，签到会被上游拒绝（9004）；请重新上传桌面端 storage.json',
        ];
    }
    $before = null;
    try {
        $before = trae_checkin_status($cred);
    } catch (Throwable $e) {
        // 读状态失败不阻断领取
    }
    if ($before !== null && $before['enable'] === false) {
        return ['state' => 'disabled', 'message' => 'Trae 当前未开放签到'];
    }
    if ($before !== null && $before['checkedIn'] === true) {
        return ['state' => 'already-claimed', 'message' => '今天已签到', 'checkin' => $before];
    }
    $doc = trae_account_post($cred, '/trae/api/v2/ug/checkin_credits/claim', '签到');
    $code = is_int($doc['code'] ?? null) ? $doc['code'] : 0;
    if ($code !== 0) {
        return [
            'state'   => 'failed',
            'message' => is_string($doc['message'] ?? null) ? $doc['message'] : ('业务码 ' . $code),
        ];
    }
    $after = null;
    try {
        $after = trae_checkin_status($cred);
    } catch (Throwable $e) {
        // 领取已成功，状态刷新失败不影响结论
    }
    $got = $after['credits'] ?? null;
    return [
        'state'   => 'claimed',
        'message' => '签到成功' . ($got !== null ? '，本次获得 ' . $got . ' 积分' : ''),
        'checkin' => $after,
    ];
}
