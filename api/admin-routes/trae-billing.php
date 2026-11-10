<?php
/**
 * 反代（Trae）计费相关路由：剩余积分 / 每日签到 / 倍率表（管理员）
 *
 * 从 api/admin-routes/trae.php 拆出，保持单文件 ≤200 行。
 * 三个路由都走 POST + 管理员会话 + CSRF，凭据由 trae_route_credential 统一解析。
 *
 * 关联：common/trae-account.php（额度/签到）、common/trae-rate.php（倍率）、
 *       api/admin-routes/trae.php（凭据解析辅助）
 */
declare(strict_types=1);

require_once __DIR__ . '/../../common/trae-vault-parse.php';
require_once __DIR__ . '/../../common/trae-auth.php';
require_once __DIR__ . '/../../common/trae-account.php';
require_once __DIR__ . '/../../common/trae-rate.php';
require_once __DIR__ . '/../../common/trae-catalog.php';
require_once __DIR__ . '/trae-request.php';

// ---------- 剩余积分 / 额度 ----------
if ($route === 'trae_credits') {
    api_csrf();
    if ($method !== 'POST') {
        api_err('仅支持 POST', 405);
    }
    $cred = trae_route_credential(api_body());
    try {
        $r = trae_fetch_credits($cred);
    } catch (Throwable $e) {
        api_err($e->getMessage(), 400);
    }
    api_ok($r);
}

// ---------- 每日签到（action 缺省=查状态，claim=领取） ----------
if ($route === 'trae_checkin') {
    api_csrf();
    if ($method !== 'POST') {
        api_err('仅支持 POST', 405);
    }
    $b = api_body();
    $cred = trae_route_credential($b);
    try {
        if (($b['action'] ?? '') === 'claim') {
            $r = trae_claim_checkin($cred);
            if ($r['state'] === 'failed') {
                api_err($r['message'], 400);
            }
            api_ok($r);
        }
        api_ok(['state' => 'status'] + trae_checkin_status($cred));
    } catch (Throwable $e) {
        api_err($e->getMessage(), 400);
    }
}

// ---------- 倍率表（独立查看，不写模型列表） ----------
if ($route === 'trae_rates') {
    api_csrf();
    if ($method !== 'POST') {
        api_err('仅支持 POST', 405);
    }
    $cred = trae_route_credential(api_body());
    $r = trae_fetch_rates($cred, trae_catalog_functions($cred));
    if (($r['map'] ?? []) === []) {
        api_err($r['error'] !== '' ? $r['error'] : '倍率注册表没有返回任何模型', 400);
    }
    api_ok([
        'count'  => count($r['map']),
        'rates'  => $r['map'],
        'url'    => $r['url'],
        'message' => '已获取 ' . count($r['map']) . ' 个模型的倍率（×0 表示当前免费，越低越便宜）',
    ]);
}
