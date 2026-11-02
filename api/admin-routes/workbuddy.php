<?php
/**
 * 反代（WorkBuddy）渠道操作路由（管理员）
 *
 * 提供新增/编辑反代源时需要的全部能力，对齐 DSH 插件
 * dsh-workbuddy-trae-qoder-connect 的功能面：
 *   wb_login_start  发起登录，返回授权链接（扫码/手机号）
 *   wb_login_poll   轮询登录结果，成功后直接返回凭据 JSON
 *   wb_credits      查询积分余额（含各套餐明细）
 *   wb_checkin      查询/执行每日签到
 *   wb_probe_effort 实测某模型支持的思考档位（哨兵拒绝法）
 *   wb_protocols    列出已登记的反代协议（前端下拉框数据源）
 *
 * 凭据来源有两种，统一由 wb_cred_from_request() 解析：
 *   - source_id：已保存的源 → 查库解密（编辑既有源的场景）
 *   - credential：内联凭据 JSON（**新增源、尚未保存**的场景，此时还没有 id）
 * 两者都没有时明确报错，不猜。
 *
 * 安全：
 *   - 全部路由要求管理员会话 + CSRF（前端 Api.call 自动带）
 *   - 凭据只在内存里流转，任何返回体都不回显 accessToken/refreshToken
 *   - 档位实测与签到是花钱/改状态的操作，因此必须 POST + CSRF
 */
declare(strict_types=1);

require_once __DIR__ . '/../../common/relay.php';
require_once __DIR__ . '/../../common/workbuddy-auth.php';
require_once __DIR__ . '/../../common/workbuddy-login.php';
require_once __DIR__ . '/../../common/workbuddy-billing.php';
require_once __DIR__ . '/../../common/workbuddy-probe-effort.php';
require_once __DIR__ . '/../../common/workbuddy-catalog.php';

/**
 * 从请求体解析出 WorkBuddy 凭据结构。
 *
 * @param array $b 请求体
 * @return array 凭据结构（accessToken/refreshToken/uid/domain/enterpriseId/expiresAtMs）
 */
function wb_cred_from_request(array $b): array
{
    $sid = (int)($b['source_id'] ?? 0);
    if ($sid > 0) {
        $st = db()->prepare('SELECT key_value FROM source_keys WHERE source_id = ? AND enabled = 1 ORDER BY id ASC LIMIT 1');
        $st->execute([$sid]);
        $kv = $st->fetchColumn();
        if (!$kv) { api_err('该源没有启用的凭据，请先填写并保存', 400); }
        $cred = workbuddy_parse_credential(key_decrypt((string)$kv));
        if ($cred === null || (string)$cred['accessToken'] === '') { api_err('该源的凭据无法解析，请重新登录', 400); }
        return $cred;
    }
    // 内联凭据：新增源尚未保存时使用
    $raw = $b['credential'] ?? null;
    if (is_array($raw)) {
        $raw = (string)json_encode($raw, JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE);
    }
    $cred = workbuddy_parse_credential(trim((string)$raw));
    if ($cred === null || (string)$cred['accessToken'] === '') {
        api_err('缺少可用凭据：请先登录 WorkBuddy，或粘贴凭据 JSON', 400);
    }
    return $cred;
}

// ---------- 列出反代协议（前端下拉框） ----------
if ($route === 'wb_protocols') {
    $out = [];
    foreach (relay_protocols() as $id => $meta) {
        $out[] = [
            'id'           => $id,
            'name'         => (string)($meta['name'] ?? $id),
            'note'         => (string)($meta['note'] ?? ''),
            'default_url'  => (string)($meta['default_url'] ?? ''),
            'credential'   => (string)($meta['credential'] ?? ''),
        ];
    }
    api_ok(['protocols' => $out]);
}

// ---------- 登录 ----------
if ($route === 'wb_login_start') {
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $b = api_body();
    $region = ($b['region'] ?? '') === 'cn' ? 'cn' : 'global';
    $r = workbuddy_login_start($region);
    if (!$r['ok']) { api_err('发起登录失败：' . $r['error'], 400); }
    api_ok(['state' => $r['state'], 'authUrl' => $r['authUrl'], 'ttl' => $r['ttl'], 'region' => $region]);
}

if ($route === 'wb_login_poll') {
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $b = api_body();
    $state  = trim((string)($b['state'] ?? ''));
    $region = ($b['region'] ?? '') === 'cn' ? 'cn' : 'global';
    if ($state === '') { api_err('缺少 state', 400); }
    $r = workbuddy_login_poll($state, $region);
    if (!$r['ok']) { api_err('登录失败：' . $r['error'], 400); }
    if ($r['status'] !== 'ready') {
        api_ok(['status' => 'waiting']);
    }
    $cred = is_array($r['credential']) ? $r['credential'] : [];
    // 只回传登录必需信息 + 凭据 JSON（用户要拿它保存），不回显 token 片段
    api_ok([
        'status'     => 'ready',
        'nickname'   => $r['nickname'],
        'uid'        => (string)($cred['uid'] ?? ''),
        'domain'     => (string)($cred['domain'] ?? ''),
        'has_refresh' => (string)($cred['refreshToken'] ?? '') !== '',
        'credential' => workbuddy_serialize_credential($cred),
    ]);
}

// ---------- 模型列表（带倍率/视觉/工具能力） ----------
//
// 与 source_fetch_models 的区别：本路由接受**内联凭据**，所以新增源
// 尚未保存时也能拉模型（source_fetch_models 必须先有 source_id）。
if ($route === 'wb_fetch_models') {
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $cred = wb_cred_from_request(api_body());
    $r = workbuddy_probe_models(['extra_headers' => '', 'use_proxy' => 0], workbuddy_serialize_credential($cred));
    if (!$r['ok']) { api_err($r['error'], 400); }
    api_ok(['models' => $r['models'], 'url' => $r['url']]);
}

// ---------- 积分 ----------
if ($route === 'wb_credits') {
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $cred = wb_cred_from_request(api_body());
    $r = workbuddy_fetch_credits($cred);
    if (!$r['ok']) { api_err('查询积分失败：' . $r['error'], 400); }
    api_ok([
        'total'    => $r['total'],
        'accounts' => $r['accounts'],
        'message'  => '剩余积分 ' . (is_numeric($r['total']) ? (string)(0 + $r['total']) : '未知'),
    ]);
}

// ---------- 签到 ----------
if ($route === 'wb_checkin') {
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $b = api_body();
    $cred = wb_cred_from_request($b);
    // action=claim 执行签到；默认只查状态
    if ((string)($b['action'] ?? '') === 'claim') {
        $r = workbuddy_claim_checkin($cred);
        if (!$r['ok']) { api_err('签到失败：' . $r['message'], 400); }
        api_ok(['state' => $r['state'], 'message' => $r['message']]);
    }
    $s = workbuddy_checkin_status($cred);
    if (!$s['ok']) { api_err('查询签到状态失败：' . $s['error'], 400); }
    api_ok([
        'supported'    => $s['supported'],
        'claimed_today' => $s['claimed_today'],
        'message'      => $s['supported']
            ? ($s['claimed_today'] ? '今天已签到' : '今天还没签到')
            : ($s['error'] !== '' ? $s['error'] : '该账号没有签到活动'),
    ]);
}

// ---------- 档位实测 ----------
if ($route === 'wb_probe_effort') {
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $b = api_body();
    $model = trim((string)($b['model'] ?? ''));
    if ($model === '') { api_err('缺少模型名', 400); }
    $cred = wb_cred_from_request($b);
    $r = workbuddy_probe_effort($cred, $model);
    api_ok([
        'model'      => $model,
        'validation' => $r['validation'],
        'efforts'    => $r['efforts'],
        'requests'   => $r['requests'],
        'reason'     => $r['reason'],
    ]);
}
