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

/**
 * 查询积分余额。
 *
 * @return array{ok:bool,total:int|float|null,accounts:array,error:string,raw:array|null}
 *         total=null 表示「上游返回了但我们没看懂」，绝不冒充 0
 */
function workbuddy_fetch_credits(array $cred): array
{
    $ent = (string)($cred['enterpriseId'] ?? '');
    // 企业号（仅国区）走单周期额度接口
    if ($ent !== '' && workbuddy_region((string)($cred['domain'] ?? '')) === 'cn') {
        return workbuddy_fetch_enterprise_credits($cred, $ent);
    }

    $now = new DateTimeImmutable('now', new DateTimeZone('Asia/Shanghai'));
    $fmt = static fn(DateTimeImmutable $d): string => $d->format('Y-m-d H:i:s');
    $r = workbuddy_billing_call('/v2/billing/meter/get-user-resource', $cred, [
        'PageNumber'               => 1,
        'PageSize'                 => 100,
        'ProductCode'              => 'p_tcaca',
        'Status'                   => [0, 3],
        'PackageEndTimeRangeBegin' => $fmt($now),
        'PackageEndTimeRangeEnd'   => $fmt($now->modify('+3185136 seconds')),
    ]);
    if (!$r['ok']) {
        return ['ok' => false, 'total' => null, 'accounts' => [], 'error' => $r['err'] !== '' ? $r['err'] : ('上游拒绝：' . ($r['msg'] !== '' ? $r['msg'] : 'HTTP ' . $r['http'])), 'raw' => null];
    }
    // 信封是多层嵌套：data.Response.Data.Accounts
    $wrapper  = $r['data'];
    $response = is_array($wrapper['Response'] ?? null) ? $wrapper['Response'] : [];
    $inner    = is_array($response['Data'] ?? null) ? $response['Data'] : [];
    $rawList  = is_array($inner['Accounts'] ?? null) ? $inner['Accounts'] : [];

    $accounts = [];
    $total    = 0;
    foreach ($rawList as $raw) {
        if (!is_array($raw)) {
            continue;
        }
        $num  = static fn(string $k): float => isset($raw[$k]) && is_numeric($raw[$k]) ? (float)$raw[$k] : 0.0;
        $size = $num('CycleCapacitySize');
        $cycleRemain = $num('CycleCapacityRemain');
        $cycleUsed   = $num('CycleCapacityUsed');
        if ($size > 0) {
            // 逐套餐 clamp 后再相加：先加总再 clamp 会让一个异常负值扣掉别家的额度
            $remain = min(max($cycleRemain, 0), $size);
            $used   = $size - $remain;
            if ($cycleUsed > $used) {
                $used = $cycleUsed;
                if ($size >= $used) {
                    $remain = $size - $used;
                }
            }
        } elseif ($cycleRemain > 0 || $cycleUsed > 0) {
            $remain = max($cycleRemain, 0);
        } else {
            $remain = max($num('CapacityRemain'), 0);
        }
        $total += $remain;
        $accounts[] = [
            'packageName' => is_string($raw['PackageName'] ?? null) && $raw['PackageName'] !== '' ? $raw['PackageName'] : '(未命名)',
            'remain'      => $remain,
            'size'        => $size > 0 ? $size : $num('CapacitySize'),
        ];
    }
    return ['ok' => true, 'total' => $total, 'accounts' => $accounts, 'error' => '', 'raw' => $inner];
}

/**
 * 企业号积分（单周期额度）。
 *
 * 官方两处调用点对字段拼写不一致（limitNum/credit vs limit_num/used_num），
 * 这里两种都接受；**一个都认不出时报错而不是返回 0**——
 * 把「没看懂」渲染成 0 会让人以为额度用光了。
 */
function workbuddy_fetch_enterprise_credits(array $cred, string $ent): array
{
    $r = workbuddy_billing_call('/v2/billing/meter/get-enterprise-resource', $cred, []);
    if (!$r['ok']) {
        return ['ok' => false, 'total' => null, 'accounts' => [], 'error' => $r['err'] !== '' ? $r['err'] : ('上游拒绝：' . ($r['msg'] !== '' ? $r['msg'] : 'HTTP ' . $r['http'])), 'raw' => null];
    }
    $d = $r['data'];
    $pick = static function (array $d, array $keys): ?float {
        foreach ($keys as $k) {
            if (isset($d[$k]) && is_numeric($d[$k])) {
                return (float)$d[$k];
            }
        }
        return null;
    };
    $limit  = $pick($d, ['limitNum', 'limit_num', 'LimitNum']);
    $used   = $pick($d, ['usedNum', 'used_num', 'UsedNum']);
    $remain = $pick($d, ['remainNum', 'remain_num', 'RemainNum', 'credit']);
    if ($remain === null && $limit !== null && $used !== null) {
        $remain = max($limit - $used, 0);
    }
    if ($remain === null) {
        return ['ok' => false, 'total' => null, 'accounts' => [], 'error' => '上游返回了无法识别的企业额度结构', 'raw' => $d];
    }
    return [
        'ok'       => true,
        'total'    => $remain,
        'accounts' => [['packageName' => '企业周期额度', 'remain' => $remain, 'size' => $limit ?? 0]],
        'error'    => '',
        'raw'      => $d,
    ];
}

/**
 * 签到状态（能否签、今天签过没）。
 *
 * @return array{ok:bool,supported:bool,claimed_today:bool,error:string,raw:array|null}
 */
function workbuddy_checkin_status(array $cred): array
{
    // 企业号不支持签到，直接给出确定结论，不打这趟注定失败的请求
    if ((string)($cred['enterpriseId'] ?? '') !== '') {
        return ['ok' => true, 'supported' => false, 'claimed_today' => false, 'error' => '企业账号不支持每日签到', 'raw' => null];
    }
    $r = workbuddy_billing_call('/v2/billing/meter/checkin-status', $cred);
    if (!$r['ok']) {
        return ['ok' => false, 'supported' => false, 'claimed_today' => false, 'error' => $r['err'] !== '' ? $r['err'] : ('上游拒绝：' . ($r['msg'] !== '' ? $r['msg'] : 'HTTP ' . $r['http'])), 'raw' => null];
    }
    $d = $r['data'];
    $claimed = false;
    foreach (['todayChecked', 'todayCheckedIn', 'checked', 'checkedIn', 'signed'] as $k) {
        if (isset($d[$k])) {
            $claimed = (bool)$d[$k];
            break;
        }
    }
    return ['ok' => true, 'supported' => true, 'claimed_today' => $claimed, 'error' => '', 'raw' => $d];
}

/**
 * 执行今日签到。
 *
 * @return array{ok:bool,state:string,message:string}
 *         state: claimed=刚领到 / already=今天已签 / unsupported=无此活动 / failed=失败
 */
function workbuddy_claim_checkin(array $cred): array
{
    if ((string)($cred['enterpriseId'] ?? '') !== '') {
        return ['ok' => true, 'state' => 'unsupported', 'message' => '企业账号不支持每日签到'];
    }
    $r = workbuddy_billing_call('/v2/billing/meter/daily-checkin', $cred);
    if ($r['ok']) {
        return ['ok' => true, 'state' => 'claimed', 'message' => '签到成功'];
    }
    $code = $r['code'] > 0 ? $r['code'] : $r['http'];
    $msg  = $r['msg'] !== '' ? $r['msg'] : ('HTTP ' . $r['http']);
    if ($code === 10001) {
        // 同码多义，只能按文案区分；宁可报「不支持」也不谎报「已签到」
        $unsupported = (bool)preg_match('/不支持|未开启|已过期|not\s+supported|unsupported|not\s+available|no\s+longer/i', $msg);
        return [
            'ok'      => true,
            'state'   => $unsupported ? 'unsupported' : 'already',
            'message' => $unsupported ? '该账号没有签到活动（' . $msg . '）' : '今天已签到，明天再来',
        ];
    }
    return ['ok' => false, 'state' => 'failed', 'message' => $msg];
}
