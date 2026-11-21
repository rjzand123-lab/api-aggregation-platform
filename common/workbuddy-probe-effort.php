<?php
/**
 * WorkBuddy 思考档位实测（哨兵拒绝法）
 *
 * 背景：上游模型目录**不声明**每个模型支持哪些 reasoning_effort（思考档位）。
 * 猜不得——有的模型只收 low/medium/high，有的额外收 xhigh/max，还有的
 * 传什么都收（根本不校验）。所以只能实测。
 *
 * 哨兵拒绝法（照抄 DSH 插件 probeModel 的判定顺序）：
 *   1. baseline（不带 effort）必须成功 —— 证明模型、凭据、链路本身是通的，
 *      否则本次结论一律 unknown（不能把"链路坏了"误判成"没有档位"）。
 *   2. 发一个随机哨兵值（如 probe_sentinel_a1b2c3）：
 *        · 若**被接受** → 上游根本不校验该字段 → non-validating，不提供任何档位
 *          （这是关键：不这么做就会把"传什么都收"误判成"所有档位都支持"）
 *        · 若被**拒绝** → 证明上游确实校验 → 才逐档扫描
 *   3. 逐档扫描候选值，只保留被接受的。
 *
 * 这样结论只有三种，且都不会撒谎：
 *   validating      = 确实校验，附上被接受的档位列表
 *   non-validating  = 不校验，档位无意义
 *   unknown         = 无法判断（附原因）
 *
 * 成本：每次实测最少 2 次、最多 2+N 次**极小**请求（max_tokens=16 或 1，
 * prompt 固定为 "ping"，不带任何用户内容）。
 *
 * 关联：
 *   - common/workbuddy-upstream.php   请求头 / prepare_body（首条 system 前置）
 *   - api/admin-routes/workbuddy.php  wb_probe_effort 路由
 */
declare(strict_types=1);

require_once __DIR__ . '/workbuddy-upstream.php';
require_once __DIR__ . '/workbuddy-probe-core.php';

/** 档位候选（与插件 PROBE_EFFORT_CANDIDATES 一致） */
const WORKBUDDY_PROBE_EFFORTS = ['low', 'medium', 'high', 'xhigh', 'max'];

/** 探测用固定 prompt（不含任何用户内容） */
const WORKBUDDY_PROBE_PROMPT = 'ping';

/** 单次探测输出的上限：越小越省钱，但国际版部分模型拒绝 1（最低 16） */
const WORKBUDDY_PROBE_MAX_TOKENS_INTL = 16;
const WORKBUDDY_PROBE_MAX_TOKENS_CN   = 1;

/** 单个档位请求超时（秒） */
const WORKBUDDY_PROBE_TIMEOUT = 30;

/** 上游错误体截断长度 */
const WORKBUDDY_PROBE_ERR_LIMIT = 300;

/**
 * 发一次探测请求。
 *
 * @return array{http:int,body:string,err:string}
 */
function workbuddy_probe_send(array $cred, string $model, ?string $effort): array
{
    $domain   = (string)($cred['domain'] ?? '');
    $region   = workbuddy_region($domain);
    $base     = workbuddy_chat_base($domain);
    $messages = [];
    if ($region === 'global') {
        // 国际版网关要求首条为 system，否则 400/11128
        $messages[] = ['role' => 'system', 'content' => 'You are a helpful assistant.'];
    }
    $messages[] = ['role' => 'user', 'content' => WORKBUDDY_PROBE_PROMPT];

    $body = [
        'model'      => $model,
        'stream'     => true,
        'messages'   => $messages,
        'max_tokens' => $region === 'global' ? WORKBUDDY_PROBE_MAX_TOKENS_INTL : WORKBUDDY_PROBE_MAX_TOKENS_CN,
    ];
    if ($effort !== null) {
        $body['reasoning_effort'] = $effort;
    }

    $ch = curl_init($base . '/v2/chat/completions');
    curl_setopt_array($ch, [
        CURLOPT_POST           => true,
        CURLOPT_POSTFIELDS     => (string)json_encode($body, JSON_UNESCAPED_UNICODE),
        CURLOPT_RETURNTRANSFER => true,
        CURLOPT_TIMEOUT        => WORKBUDDY_PROBE_TIMEOUT,
        CURLOPT_CONNECTTIMEOUT => 8,
        CURLOPT_FOLLOWLOCATION => false,
        CURLOPT_HTTPHEADER     => workbuddy_upstream_headers($cred, (string)$cred['accessToken']),
    ]);
    $raw  = curl_exec($ch);
    $http = (int)curl_getinfo($ch, CURLINFO_RESPONSE_CODE);
    $err  = (string)curl_error($ch);
    curl_close($ch);
    return ['http' => $http, 'body' => is_string($raw) ? $raw : '', 'err' => $err];
}

/** 把一次失败转成可读原因 */
function workbuddy_probe_reason(string $stage, array $r): string
{
    $detail = '';
    if ($r['err'] !== '') {
        $detail = ' (' . $r['err'] . ')';
    } elseif ($r['body'] !== '') {
        $detail = ' ' . mb_substr(trim($r['body']), 0, WORKBUDDY_PROBE_ERR_LIMIT);
    }
    return $stage . ' HTTP ' . $r['http'] . $detail;
}

/**
 * 实测一个模型支持哪些思考档位。
 *
 * @return array{validation:string,efforts:array,requests:int,reason:string}
 *         validation: validating / non-validating / unknown
 */
function workbuddy_probe_effort(array $cred, string $model): array
{
    $requests = 0;

    // 1) baseline：必须成功，否则无从判断
    $requests++;
    $base = workbuddy_probe_send($cred, $model, null);
    if (!workbuddy_probe_accepted($base['http'], $base['body'])) {
        return ['validation' => 'unknown', 'efforts' => [], 'requests' => $requests,
                'reason' => workbuddy_probe_reason('baseline', $base)];
    }

    // 2) 哨兵：若被接受 → 上游不校验该字段 → 档位无意义
    $requests++;
    $sentinel = workbuddy_probe_send($cred, $model, workbuddy_probe_sentinel());
    if (workbuddy_probe_accepted($sentinel['http'], $sentinel['body'])) {
        return ['validation' => 'non-validating', 'efforts' => [], 'requests' => $requests,
                'reason' => '上游不校验 reasoning_effort，任何档位都会被接受，因此不提供档位选项'];
    }
    if (!workbuddy_probe_is_effort_rejection($sentinel['http'], $sentinel['body'])) {
        return ['validation' => 'unknown', 'efforts' => [], 'requests' => $requests,
                'reason' => workbuddy_probe_reason('sentinel', $sentinel)];
    }

    // 3) 逐档扫描
    $accepted = [];
    foreach (WORKBUDDY_PROBE_EFFORTS as $effort) {
        $requests++;
        $r = workbuddy_probe_send($cred, $model, $effort);
        if (workbuddy_probe_accepted($r['http'], $r['body'])) {
            $accepted[] = $effort;
            continue;
        }
        if (workbuddy_probe_is_effort_rejection($r['http'], $r['body'])) {
            continue;
        }
        // 出现无法归因的失败：整轮作废，不返回半份结论
        return ['validation' => 'unknown', 'efforts' => [], 'requests' => $requests,
                'reason' => workbuddy_probe_reason('level ' . $effort, $r)];
    }
    return ['validation' => 'validating', 'efforts' => $accepted, 'requests' => $requests, 'reason' => ''];
}
