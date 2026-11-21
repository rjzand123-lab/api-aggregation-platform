<?php
/**
 * WorkBuddy 积分（额度）与每日签到查询
 *
 * 职责：把上游的「还剩多少积分」「今天签到了没」翻译成前端能直接显示的结构。
 *
 * 接口（照抄 DSH 插件实测路径，base 与 chat 不同，见 workbuddy_billing_base）：
 *   - 积分：POST {billing_base}/v2/billing/meter/get-user-resource
 *   - 签到状态：POST {billing_base}/v2/billing/meter/checkin-status
 *   - 执行签到：POST {billing_base}/v2/billing/meter/daily-checkin
 *
 * 三个实测坑（改写自插件 variants 里的注释，均为 2026-09/10 实测）：
 *   1. 企业号（凭据带 enterpriseId）积分走另一条链路（单周期额度而非套餐列表），
 *      且**不支持每日签到**（上游固定 400/10001）。
 *   2. 同一个 code=10001 有三种含义，只能靠文案区分：
 *        个人版「今天已签到」       → already
 *        国际版「签到活动未开启」   → unsupported（该账号根本没有这个活动）
 *        企业版「企业账号不支持」   → unsupported
 *      把国际版那条当成「已签到」就是**谎报**，所以必须按文案判定。
 *   3. 上游偶发 CycleCapacityRemain > CycleCapacitySize，需逐套餐 clamp 后相加，
 *      否则面板会显示比官方客户端更多的积分。
 *
 * 关联：
 *   - common/workbuddy-auth.php       区域判定 / billing 基址
 *   - common/workbuddy-upstream.php   请求头（billing 用同款身份块，但不带 X-Agent-*）
 *   - api/admin-routes/workbuddy.php  wb_credits / wb_checkin 路由
 */
declare(strict_types=1);

require_once __DIR__ . '/workbuddy-auth.php';
require_once __DIR__ . '/workbuddy-upstream.php';
require_once __DIR__ . '/workbuddy-credits.php';
require_once __DIR__ . '/workbuddy-checkin.php';

/** 计费类请求超时（秒） */
const WORKBUDDY_BILLING_TIMEOUT = 20;

/**
 * 计费接口基址：与 chat 基址不同。
 * 国际版走 www.workbuddy.ai，国区走 www.codebuddy.cn（chat 的国区是 copilot.tencent.com）。
 */
function workbuddy_billing_base(string $domain): string
{
    return workbuddy_region($domain) === 'global' ? 'https://www.workbuddy.ai' : 'https://www.codebuddy.cn';
}

/**
 * 计费请求头。
 *
 * 与 chat 的差别：**不带** X-Agent-Intent / X-Agent-Purpose（它们描述一次对话，
 * 签到/查积分不是对话）；其余身份块保持一致（缺 UA 会暴露 Node/curl 默认值，
 * 是比任何缺失头都更明显的破绽）。
 */
function workbuddy_billing_headers(array $cred): array
{
    $domain = (string)($cred['domain'] ?? '');
    $token  = (string)($cred['accessToken'] ?? '');
    $uid    = (string)($cred['uid'] ?? '');
    $ent    = (string)($cred['enterpriseId'] ?? '');
    $origin = workbuddy_origin($domain);

    $headers = [
        'Accept: application/json',
        'Content-Type: application/json',
        'X-Requested-With: XMLHttpRequest',
        'Origin: ' . $origin,
        'Referer: ' . $origin . '/',
        'User-Agent: ' . WORKBUDDY_CLIENT_UA,
        'X-Product: SaaS',
        'X-IDE-Type: WorkBuddy',
        'X-IDE-Name: WorkBuddy',
        'X-IDE-Version: ' . WORKBUDDY_CLIENT_VERSION,
        'X-Private-Data: true',
        'x-codebuddy-request: 1',
        'Authorization: Bearer ' . $token,
    ];
    if ($uid !== '') {
        $headers[] = 'X-User-Id: ' . $uid;
    } else {
        $headers[] = 'X-No-User-Id: 1';
    }
    if ($ent !== '') {
        // 企业号：三个 ID 头都要带（与插件 billingHeaders 一致）
        $headers[] = 'X-Enterprise-Id: ' . $ent;
        $headers[] = 'X-Tenant-Id: ' . $ent;
    }
    if ($domain !== '') {
        $headers[] = 'X-Domain: ' . $domain;
    }
    // 设备身份与 chat 同一份：查积分/签到虽然不消耗额度，但上游同样校验
    // 「这台设备是谁」，漏发会让同一账号在对话与计费两条链路上表现为两台机器。
    foreach (workbuddy_device_headers($uid) as $h) {
        $headers[] = $h;
    }
    return $headers;
}

/**
 * POST 一次计费接口并解析信封。
 *
 * @return array{ok:bool,http:int,code:int,msg:string,data:array,err:string}
 */
function workbuddy_billing_call(string $path, array $cred, array $body = []): array
{
    $url = workbuddy_billing_base((string)($cred['domain'] ?? '')) . $path;
    $ch  = curl_init($url);
    curl_setopt_array($ch, [
        CURLOPT_POST           => true,
        CURLOPT_POSTFIELDS     => (string)json_encode($body === [] ? new stdClass() : $body),
        CURLOPT_RETURNTRANSFER => true,
        CURLOPT_TIMEOUT        => WORKBUDDY_BILLING_TIMEOUT,
        CURLOPT_CONNECTTIMEOUT => 8,
        CURLOPT_FOLLOWLOCATION => false,
        CURLOPT_HTTPHEADER     => workbuddy_billing_headers($cred),
    ]);
    $raw  = curl_exec($ch);
    $http = (int)curl_getinfo($ch, CURLINFO_RESPONSE_CODE);
    $err  = (string)curl_error($ch);
    curl_close($ch);

    if (!is_string($raw)) {
        return ['ok' => false, 'http' => $http, 'code' => -1, 'msg' => '', 'data' => [], 'err' => $err !== '' ? $err : '请求失败'];
    }
    $j = json_decode($raw, true);
    if (!is_array($j)) {
        return ['ok' => false, 'http' => $http, 'code' => -1, 'msg' => '', 'data' => [], 'err' => '响应不是 JSON'];
    }
    $code = (int)($j['code'] ?? -1);
    return [
        'ok'   => $http >= 200 && $http < 300 && $code === 0,
        'http' => $http,
        'code' => $code,
        'msg'  => (string)($j['msg'] ?? ''),
        'data' => is_array($j['data'] ?? null) ? $j['data'] : [],
        'err'  => '',
    ];
}
