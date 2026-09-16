<?php
/**
 * 后台系统设置路由：注册开关（settings 表）+ 最近注册审计 + 会话空闲超时
 * 仅管理员会话可访问（api/admin.php 在分发前已 api_require_admin）。
 */
declare(strict_types=1);

require_once __DIR__ . '/../../common/register.php';

if ($route === 'register_status') {
    $recent = [];
    if (db_has_table('user_registrations')) {
        $recent = db()->query(
            'SELECT username, ip, created_at FROM user_registrations ORDER BY id DESC LIMIT 20'
        )->fetchAll();
    }
    api_ok(['enabled' => register_enabled() ? 1 : 0, 'recent' => $recent]);
}

if ($route === 'register_set') {
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $on = (int)(api_body()['enabled'] ?? 0) === 1 ? 1 : 0;
    setting_put('register_enabled', (string)$on);
    api_ok(['enabled' => $on]);
}

if ($route === 'session_settings') {
    api_ok(['idle_timeout' => session_idle_timeout()]);
}

if ($route === 'session_set') {
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $minutes = (int)(api_body()['idle_timeout'] ?? 0);
    if ($minutes < 0 || $minutes > 10080) { api_err('超时分钟数须为 0-10080（0=不限制）'); }
    setting_put('session_idle_timeout', (string)$minutes);
    api_ok(['idle_timeout' => $minutes]);
}

// ---------- 营销激励：注册赠额 + 每日签到 ----------
if ($route === 'marketing_settings') {
    api_ok([
        'signup_bonus'   => (float)setting_get('signup_bonus', '0'),
        'checkin_enabled'=> setting_get('checkin_enabled', '0') === '1' ? 1 : 0,
        'checkin_min'    => (float)setting_get('checkin_min', '0'),
        'checkin_max'    => (float)setting_get('checkin_max', '0'),
    ]);
}

if ($route === 'marketing_set') {
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $b = api_body();
    $signup = round((float)($b['signup_bonus'] ?? 0), 2);
    if ($signup < 0 || $signup > 1000) { api_err('注册赠额须为 0-1000 元（0=不送）'); }
    $enabled = (int)($b['checkin_enabled'] ?? 0) === 1 ? 1 : 0;
    $min = round((float)($b['checkin_min'] ?? 0), 2);
    $max = round((float)($b['checkin_max'] ?? 0), 2);
    if ($min < 0 || $max < 0 || $min > 100 || $max > 100) { api_err('签到金额须为 0-100 元'); }
    if ($enabled && ($min <= 0 || $max <= 0)) { api_err('开启签到须填写大于 0 的金额区间'); }
    if ($enabled && $min > $max) { api_err('签到金额下限不能大于上限'); }
    setting_put('signup_bonus', (string)$signup);
    setting_put('checkin_enabled', (string)$enabled);
    setting_put('checkin_min', (string)$min);
    setting_put('checkin_max', (string)$max);
    api_ok(['saved' => 1]);
}