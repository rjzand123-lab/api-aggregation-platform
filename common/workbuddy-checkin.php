<?php
/**
 * WorkBuddy 每日签到：状态查询 + 执行签到
 * 由 common/workbuddy-billing.php 加载；依赖其 workbuddy_billing_call() 计费请求底座。
 */
declare(strict_types=1);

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
