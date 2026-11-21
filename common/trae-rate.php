<?php
/**
 * Trae 模型消耗倍率（protocol=trae 专用）
 *
 * 倍率是「模型配置注册表」下发的：POST {gateway}/api/ide/v1/batch_get_detail_param
 * （与推理同网关，命名空间 /api/ide/v1/**），响应约 1.4MB。
 *
 * 三个请求头一个都不能少，且失败方式都不直观：
 *   X-Ide-Token        缺 → 401 + code:1001
 *   X-App-Id           缺 → 200 但只剩 1.3KB 空壳（无任何 config）
 *   X-Ide-Version-Code 用小值 → 200 但只回 6.5KB 空壳（**静默降级，最坑**）
 * 所以版本号必须取凭据里的 appVersionCode（= product.json buildId），不能另设魔法值。
 *
 * 取值路径（display_contact_config 是**字符串化的 JSON**，要先解一层）：
 *   function_configs[].config_info_list[].config_name            → 模型 id
 *     display_contact_config.consumption_rate.data.rate          → 当前倍率
 *     display_contact_config.discount.data.consumption_rate      → 会员价
 *     display_contact_config.activity_discount.data.current.consumption_rate → 活动价
 *
 * ⚠️ functions 数组长度对上游延迟是非线性的（9 个约 10s，12 个会超时），必须分批。
 *
 * 关联：common/trae-auth.php、common/trae-catalog.php
 */
declare(strict_types=1);

require_once __DIR__ . '/trae-auth.php';

/** 单批查询的 function 数上限（实测 12 个会整条请求被上游掐住） */
const TRAE_RATE_CHUNK = 6;

/** 把「JSON 藏在字符串里」的字段解出来（上游 display_contact_config 即此类） */
function trae_embedded_json(mixed $v): ?array
{
    if (is_array($v)) {
        return $v;
    }
    if (!is_string($v) || trim($v) === '') {
        return null;
    }
    $j = json_decode($v, true);
    return is_array($j) ? $j : null;
}

/** 倍率宽容读取：非有限数当缺失，同时容忍数字串 */
function trae_rate_number(mixed $v): ?float
{
    if (is_int($v) || is_float($v)) {
        return is_finite((float)$v) ? (float)$v : null;
    }
    if (is_string($v) && trim($v) !== '' && is_numeric(trim($v))) {
        $f = (float)trim($v);
        return is_finite($f) ? $f : null;
    }
    return null;
}

/**
 * 从注册表文档抽出 model_id => {rate, rateDiscount, rateActivity}（纯函数，不联网）。
 * 同一模型可能出现在多个 function 下，取值一致；先到先得，避免由遍历顺序决定显示。
 */
function trae_parse_rates(array $doc): array
{
    $out = [];
    $configs = is_array($doc['function_configs'] ?? null) ? $doc['function_configs'] : [];
    foreach ($configs as $fn) {
        $list = is_array($fn['config_info_list'] ?? null) ? $fn['config_info_list'] : [];
        foreach ($list as $entry) {
            if (!is_array($entry)) {
                continue;
            }
            $id = trim((string)($entry['config_name'] ?? ''));
            if ($id === '') {
                continue;
            }
            $contact = trae_embedded_json($entry['display_contact_config'] ?? null);
            if ($contact === null) {
                continue;
            }
            $rateDoc = trae_embedded_json($contact['consumption_rate'] ?? null);
            $discount = trae_embedded_json($contact['discount'] ?? null);
            $activity = trae_embedded_json($contact['activity_discount'] ?? null);
            $discountData = is_array($discount['data'] ?? null) ? $discount['data'] : [];
            $activityData = is_array($activity['data'] ?? null) ? $activity['data'] : [];
            $activityCurrent = is_array($activityData['current'] ?? null) ? $activityData['current'] : [];

            // 少数模型只有会员折扣、没有 consumption_rate，要退回折扣块里的原价
            $rate = trae_rate_number(is_array($rateDoc['data'] ?? null) ? ($rateDoc['data']['rate'] ?? null) : null)
                ?? trae_rate_number($discountData['original_consumption_rate'] ?? null)
                ?? trae_rate_number($discountData['consumption_rate'] ?? null);
            $rateDiscount = trae_rate_number($discountData['consumption_rate'] ?? null);
            $rateActivity = trae_rate_number($activityCurrent['consumption_rate'] ?? null);
            if ($rate === null && $rateDiscount === null && $rateActivity === null) {
                continue;
            }
            if (!isset($out[$id])) {
                $out[$id] = [
                    'rate'         => $rate,
                    'rateDiscount' => $rateDiscount,
                    'rateActivity' => $rateActivity,
                ];
            }
        }
    }
    return $out;
}

/**
 * 拉一次倍率注册表（分批，单批失败不影响其它批）。
 * @param string[] $functions 要查的 function 槽位
 * @return array{map:array,error:string,url:string}
 */
function trae_fetch_rates(array $cred, array $functions): array
{
    $gateway = rtrim(trim((string)($cred['gateway'] ?? '')), '/');
    if (!trae_gateway_allowed($gateway)) {
        return ['map' => [], 'error' => 'Trae 凭据里的 gateway 不是官方域名，已拒绝', 'url' => ''];
    }
    $url = $gateway . '/api/ide/v1/batch_get_detail_param';
    $functions = array_values(array_filter(array_map('strval', $functions), fn($f) => $f !== ''));
    if ($functions === []) {
        return ['map' => [], 'error' => '没有可查询的 function 槽位', 'url' => $url];
    }
    $token = (string)($cred['token'] ?? '');
    $headers = [
        'Content-Type: application/json',
        'Accept: */*',
        'X-Ide-Token: ' . $token,
        'X-App-Id: ' . (string)($cred['appId'] ?? ''),
        'X-Ide-Version-Code: ' . (string)($cred['appVersionCode'] ?? ''),
        'User-Agent: TraeClient/TTNet',
    ];
    // 与账号/对话链路同一份派生设备号，避免同一账号在两处表现为两台设备
    $deviceId = trae_device_id($cred);
    if ($deviceId !== '') {
        $headers[] = 'X-Device-Id: ' . $deviceId;
    }

    $map = [];
    $errors = [];
    foreach (array_chunk($functions, TRAE_RATE_CHUNK) as $batch) {
        $body = (string)json_encode([
            'functions'                => $batch,
            'agent_type'               => '',
            'current_config_info'      => ['config_name' => '', 'is_custom_model' => false],
            'mode_type'                => 0,
            'access_type'              => 1,
            'ab_force_vids'            => '',
            'ab_autotest_advanced_mode' => 0,
            'show_custom_model'        => true,
        ], JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES);
        $ch = curl_init($url);
        curl_setopt_array($ch, [
            CURLOPT_RETURNTRANSFER => true,
            CURLOPT_CONNECTTIMEOUT => 8,
            CURLOPT_TIMEOUT        => 45, // 响应 ~1.4MB，上游实测 0.4~27s
            CURLOPT_POST           => true,
            CURLOPT_POSTFIELDS     => $body,
            CURLOPT_HTTPHEADER     => $headers,
            CURLOPT_FOLLOWLOCATION => false,
        ]);
        $raw = curl_exec($ch);
        $http = (int)curl_getinfo($ch, CURLINFO_RESPONSE_CODE);
        $err = (string)curl_error($ch);
        if ($err !== '') {
            $errors[] = '连不上 Trae 网关：' . $err;
            continue;
        }
        if ($http < 200 || $http >= 300) {
            $errors[] = 'HTTP ' . $http . '（token 可能已过期）';
            continue;
        }
        $doc = json_decode(is_string($raw) ? $raw : '', true);
        if (!is_array($doc)) {
            $errors[] = '返回的不是 JSON';
            continue;
        }
        foreach (trae_parse_rates($doc) as $id => $info) {
            $map[$id] = $info;
        }
    }
    return [
        'map'   => $map,
        'error' => $map === [] ? implode('；', array_unique($errors)) : '',
        'url'   => $url,
    ];
}
