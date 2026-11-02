<?php
/**
 * WorkBuddy 扫码/手机号登录（protocol=workbuddy 专用）
 *
 * 职责：把一个上游账号「登进来」，产出可用的凭据 JSON。
 * 这是反代渠道唯一的凭据来源——用户不需要理解 accessToken / refreshToken，
 * 只需点「登录」→ 浏览器打开授权链接扫码 → 凭据自动落库。
 *
 * 上游协议（照抄 DSH 插件 dsh-workbuddy-trae-qoder-connect 实测路径）：
 *   1. POST {chat_base}/v2/plugin/auth/state?platform=CLI  → {state, authUrl}
 *   2. 用户在任意浏览器打开 authUrl（页面自带二维码 / 手机号短信登录）
 *   3. GET  {chat_base}/v2/plugin/auth/token?state=…       → {accessToken, refreshToken, expiresIn, domain}
 *   4. GET  {chat_base}/v2/plugin/login/account?state=…    → {uid, nickname, enterpriseId}
 *
 * 关键实测事实（2026-11-02 验证）：
 *   - 未授权时上游回 HTTP 200 + {code:11217,msg:"login ing..."}；
 *     **不存在的 state 返回完全相同的响应**，所以「授权码是否过期」无法从上游判断，
 *     只能由调用方（前端）自己的倒计时控制，这里不做也能做不了的区分。
 *   - platform=CLI 不是装饰：它决定签发「CLI 形状」的 token，插件/网关才能用。
 *
 * 设计取舍：**无状态**。state 由前端持有，每次轮询原样带回，
 * 服务端不落库、不占 Redis——登录是一次性动作，持久化 state 只会带来清理负担；
 * 服务端只负责转发，并把结果整理成凭据 JSON 返回。
 *
 * 关联：
 *   - common/workbuddy-auth.php      凭据结构 / 区域判定 / chat 基址
 *   - api/admin-routes/workbuddy.php wb_login_start / wb_login_poll 路由
 */
declare(strict_types=1);

require_once __DIR__ . '/workbuddy-auth.php';

/** 登录类请求超时（秒） */
const WORKBUDDY_LOGIN_TIMEOUT = 20;

/** 授权码有效期（秒）—— 前端倒计时用，上游不提供 */
const WORKBUDDY_LOGIN_STATE_TTL = 900;

/**
 * 登录相关请求头（无凭据时也要带完整客户端身份块）。
 *
 * 与 chatHeaders 的区别：不参与 chatbot 对话，所以**不带**
 * X-Agent-Intent / X-Agent-Purpose（它们描述一次对话，登录不是对话）。
 */
function workbuddy_login_headers(string $region): array
{
    $origin = $region === 'global' ? 'https://www.workbuddy.ai' : 'https://www.codebuddy.cn';
    return [
        'Accept: application/json, text/plain, */*',
        'Content-Type: application/json',
        'X-Requested-With: XMLHttpRequest',
        'Origin: ' . $origin,
        'Referer: ' . $origin . '/',
        'User-Agent: ' . WORKBUDDY_CLIENT_UA_LOGIN,
        'X-Product: SaaS',
        'X-IDE-Type: WorkBuddy',
        'X-IDE-Name: WorkBuddy',
        'X-IDE-Version: ' . WORKBUDDY_CLIENT_VERSION_LOGIN,
        'X-Private-Data: true',
        'x-codebuddy-request: 1',
    ];
}

/** 登录用 UA（与 chat 共用同一款桌面客户端字符串） */
const WORKBUDDY_CLIENT_UA_LOGIN = 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) WorkBuddy/5.7.0 Chrome/128.0.0.0 Electron/32.0.0 Safari/537.36';

/** 登录用客户端版本号 */
const WORKBUDDY_CLIENT_VERSION_LOGIN = '5.7.6';

/**
 * 发一次登录类请求并解析上游信封。
 *
 * @return array{http:int,ok:bool,code:int,msg:string,data:array,err:string}
 */
function workbuddy_login_call(string $method, string $url, array $headers): array
{
    $ch = curl_init($url);
    $opts = [
        CURLOPT_RETURNTRANSFER => true,
        CURLOPT_TIMEOUT        => WORKBUDDY_LOGIN_TIMEOUT,
        CURLOPT_CONNECTTIMEOUT => 8,
        CURLOPT_FOLLOWLOCATION => false,
        CURLOPT_HTTPHEADER     => $headers,
    ];
    if (strtoupper($method) === 'POST') {
        $opts[CURLOPT_POST] = true;
        $opts[CURLOPT_POSTFIELDS] = '{}';
    }
    curl_setopt_array($ch, $opts);
    $raw  = curl_exec($ch);
    $http = (int)curl_getinfo($ch, CURLINFO_RESPONSE_CODE);
    $err  = (string)curl_error($ch);
    curl_close($ch);

    if (!is_string($raw)) {
        return ['http' => $http, 'ok' => false, 'code' => -1, 'msg' => '', 'data' => [], 'err' => $err !== '' ? $err : '请求失败'];
    }
    $j = json_decode($raw, true);
    if (!is_array($j)) {
        return ['http' => $http, 'ok' => false, 'code' => -1, 'msg' => '', 'data' => [], 'err' => '响应不是 JSON'];
    }
    $code = (int)($j['code'] ?? -1);
    return [
        'http' => $http,
        'ok'   => $http >= 200 && $http < 300 && $code === 0,
        'code' => $code,
        'msg'  => (string)($j['msg'] ?? ''),
        'data' => is_array($j['data'] ?? null) ? $j['data'] : [],
        'err'  => '',
    ];
}

/**
 * 发起登录，返回授权链接。
 *
 * @param string $region 'global'（国际版）或 'cn'（国区）
 * @return array{ok:bool,authUrl:string,state:string,ttl:int,error:string}
 */
function workbuddy_login_start(string $region): array
{
    $region = $region === 'global' ? 'global' : 'cn';
    $base   = $region === 'global' ? 'https://www.workbuddy.ai' : 'https://copilot.tencent.com';
    $r = workbuddy_login_call('POST', $base . '/v2/plugin/auth/state?platform=CLI', workbuddy_login_headers($region));
    if (!$r['ok']) {
        return ['ok' => false, 'authUrl' => '', 'state' => '', 'ttl' => 0, 'error' => $r['err'] !== '' ? $r['err'] : ('上游拒绝：' . ($r['msg'] !== '' ? $r['msg'] : 'HTTP ' . $r['http']))];
    }
    $state   = (string)($r['data']['state'] ?? '');
    $authUrl = (string)($r['data']['authUrl'] ?? '');
    if ($state === '' || $authUrl === '') {
        return ['ok' => false, 'authUrl' => '', 'state' => '', 'ttl' => 0, 'error' => '上游未返回 state/authUrl'];
    }
    return ['ok' => true, 'authUrl' => $authUrl, 'state' => $state, 'ttl' => WORKBUDDY_LOGIN_STATE_TTL, 'error' => ''];
}

/**
 * 轮询登录结果。
 *
 * @param string $state  登录流程的 state
 * @param string $region 'global' | 'cn'
 * @return array{ok:bool,status:string,error:string,credential:array|null,nickname:string}
 *         status: waiting=等待用户授权 / ready=已登录
 */
function workbuddy_login_poll(string $state, string $region): array
{
    $region = $region === 'global' ? 'global' : 'cn';
    if (!preg_match('/^[0-9a-f-]{20,64}$/i', $state)) {
        return ['ok' => false, 'status' => 'failed', 'error' => 'state 格式不合法', 'credential' => null, 'nickname' => ''];
    }
    $base = $region === 'global' ? 'https://www.workbuddy.ai' : 'https://copilot.tencent.com';
    $hdrs = workbuddy_login_headers($region);
    $q    = '?state=' . urlencode($state);

    // 1) 换 token
    $t = workbuddy_login_call('GET', $base . '/v2/plugin/auth/token' . $q, $hdrs);
    $access = (string)($t['data']['accessToken'] ?? '');
    if ($access === '') {
        // 11217 / 未授权：一律视为「还在等」——上游对不存在的 state 也给同样响应，
        // 所以这里不能区分「过期」，过期由前端倒计时负责
        return ['ok' => true, 'status' => 'waiting', 'error' => '', 'credential' => null, 'nickname' => ''];
    }

    // 2) 拿账号信息（uid / enterpriseId 决定后续权限与请求头）
    $accHdrs   = $hdrs;
    $accHdrs[] = 'Authorization: Bearer ' . $access;
    $a = workbuddy_login_call('GET', $base . '/v2/plugin/login/account' . $q, $accHdrs);
    $uid = (string)($a['data']['uid'] ?? '');
    if ($uid === '') {
        // token 有了但账号还没就绪：继续等，避免把半份凭据交给用户
        return ['ok' => true, 'status' => 'waiting', 'error' => '', 'credential' => null, 'nickname' => ''];
    }

    $expiresIn = (int)($t['data']['expiresIn'] ?? 0);
    $cred = [
        'accessToken'  => $access,
        'refreshToken' => (string)($t['data']['refreshToken'] ?? ''),
        'uid'          => $uid,
        'domain'       => (string)($t['data']['domain'] ?? ''),
        'enterpriseId' => (string)($a['data']['enterpriseId'] ?? ''),
        'expiresAtMs'  => $expiresIn > 0 ? (int)((time() + $expiresIn) * 1000) : 0,
    ];
    return [
        'ok'         => true,
        'status'     => 'ready',
        'error'      => '',
        'credential' => $cred,
        'nickname'   => (string)($a['data']['nickname'] ?? ''),
    ];
}
