<?php
/**
 * Trae 模型目录（protocol=trae 专用）
 *
 * Trae 没有公开的 /models 接口。真实目录在桌面端 state.vscdb 的 model_list_map 里，
 * 服务端拿不到；但倍率注册表接口（/api/ide/v1/batch_get_detail_param）会返回
 * **该产品全部模型的 config_name + consumption_rate**，正好可以当目录用：
 *   有倍率数据 → 用注册表里的模型名（真实、带倍率）
 *   拿不到     → 退回静态兜底 7 个（保证首次接入不至于空列表）
 * 管理员仍可在源里手动增删模型。
 *
 * 关联：common/trae-auth.php、common/trae-rate.php、common/probe-source.php
 */
declare(strict_types=1);

require_once __DIR__ . '/trae-auth.php';
require_once __DIR__ . '/trae-rate.php';
// source_probe_http 定义在 probe-source.php；本文件正是由它按需加载，
// require_once 命中已加载文件不会循环。
require_once __DIR__ . '/probe-source.php';

/**
 * 兜底模型名（仅当倍率注册表拉不到时用）。
 *
 * ⚠️ 这些是 **Trae CN IDE** 侧实测出现过的名字，不是旧 SOLO 产品线那批
 * （旧名单里的 `DeepSeek-V4-Flash-Official` 已是历史命名，IDE 现显示
 * `DeepSeek-V4.1-Flash`）。但兜底名单**天生会过时**——真实目录以倍率注册表
 * 返回的 config_name 为准（trae_fetch_rates 的 map 键），这里只保证首次接入
 * 不至于空列表。
 */
function trae_fallback_models(): array
{
    // 键 = 上游内部 ID（请求必须用它），值 = IDE 界面显示名。
    // 例：IDE 显示 DeepSeek-V4.1-Flash，但内部 ID 是 DeepSeek-V4-Flash。
    return [
        'DeepSeek-V4-Flash'        => 'DeepSeek-V4.1-Flash',
        'DeepSeek-V4-Pro'          => 'DeepSeek-V4-Pro',
        'glm-5.3'                  => 'GLM-5.3',
        'glm-5.3-flash'            => 'GLM-5.3-Flash',
        'kimi-k3'                  => 'Kimi-K3',
        'kimi-k2.8-preview'        => 'Kimi-K2.8-Preview',
        'qwen3.8-max'              => 'Qwen3.8-Max',
        'qwen3.8-flash'            => 'Qwen3.8-Flash',
        'minimax-m3'               => 'MiniMax-M3',
        'doubao-seed-2.1-pro'      => 'Doubao-Seed-2.1-Pro',
    ];
}

/**
 * 要查询的 function 槽位：Trae CN 的三个分组 + 凭据里的默认槽位。
 * 槽位越多响应越慢（非线性），去重后分批查。
 */
function trae_catalog_functions(array $cred): array
{
    $slots = ['solo_agent', 'chat_v3', 'builder_v3'];
    $f = trim((string)($cred['function'] ?? ''));
    if ($f !== '') {
        $slots[] = $f;
    }
    return array_values(array_unique($slots));
}

/** 只读探测：验证 token 可用（不消耗额度） */
function trae_probe_endpoint(array $cred): array
{
    $gateway = rtrim(trim((string)($cred['gateway'] ?? '')), '/');
    if (!trae_gateway_allowed($gateway)) {
        return ['ok' => false, 'error' => 'Trae 凭据里的 gateway 不是官方域名，已拒绝'];
    }
    $url = $gateway . '/api/ide/v1/batch_get_detail_param';
    $token = (string)($cred['token'] ?? '');
    $headers = [
        'Content-Type: application/json',
        'Accept: */*',
        'X-Ide-Token: ' . $token,
        'X-App-Id: ' . (string)($cred['appId'] ?? ''),
        'X-Ide-Version-Code: ' . (string)($cred['appVersionCode'] ?? ''),
        'User-Agent: TraeClient/TTNet',
    ];
    $body = (string)json_encode([
        'functions'           => [trim((string)($cred['function'] ?? 'solo_agent'))],
        'agent_type'          => '',
        'current_config_info' => ['config_name' => '', 'is_custom_model' => false],
        'mode_type'           => 0,
        'access_type'         => 1,
        'ab_force_vids'       => '',
        'ab_autotest_advanced_mode' => 0,
        'show_custom_model'   => true,
    ], JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES);
    $r = source_probe_http('POST', $url, $headers, $body, false);
    if ($r['err'] !== '') {
        return ['ok' => false, 'error' => '连不上 Trae 网关：' . $r['err']];
    }
    if ($r['http'] < 200 || $r['http'] >= 300) {
        return ['ok' => false, 'error' => 'Trae 网关返回 HTTP ' . $r['http'] . '（token 可能已过期，请重新上传凭据）'];
    }
    return ['ok' => true, 'url' => $url];
}

/**
 * 拉模型目录（含倍率）。
 * @return array{ok:bool,models:array,url:string,error:string,count:int}
 */
function trae_probe_models(array $source, string $key): array
{
    $cred = trae_parse_credential_json($key);
    if ($cred === null) {
        return ['ok' => false, 'models' => [], 'url' => '', 'error' => 'Trae 凭据格式不对：请上传 storage.json 或粘贴凭据 JSON', 'count' => 0];
    }
    $err = trae_credential_error($cred);
    if ($err !== '') {
        return ['ok' => false, 'models' => [], 'url' => '', 'error' => $err, 'count' => 0];
    }
    // 1) 连通性校验（只读、不烧额度）
    $probe = trae_probe_endpoint($cred);
    if (!$probe['ok']) {
        return ['ok' => false, 'models' => [], 'url' => (string)($probe['url'] ?? ''), 'error' => (string)$probe['error'], 'count' => 0];
    }
    // 2) 倍率注册表**只用来查倍率**，不当目录用。
    //    注册表是「配置注册表」（实测 302 条 config），包含 IDE 界面上根本不显示的
    //    配置项；拿它全量当模型列表会冒出用户没见过的模型名。真实目录请用
    //    「上传 models.json」（common/trae-models.php）。
    //    这里只拿注册表给兜底名单里的同名模型补倍率。
    $rates = trae_fetch_rates($cred, trae_catalog_functions($cred));
    $map = is_array($rates['map'] ?? null) ? $rates['map'] : [];
    $out = [];
    foreach (trae_fallback_models() as $id => $display) {
        $info = $map[$id] ?? null;
        $out[] = [
            'id'           => $id,
            'name'         => $display,
            'vision'       => false,
            'multiplier'   => is_array($info) ? ($info['rate'] ?? null) : null,
            'rateDiscount' => is_array($info) ? ($info['rateDiscount'] ?? null) : null,
            'rateActivity' => is_array($info) ? ($info['rateActivity'] ?? null) : null,
        ];
    }
    // 兜底名单只是「参考」，不是该账号的真实目录 —— 必须说清楚，
    // 否则用户会把它当成 IDE 里那份（曾导致「为什么列出的模型我账号里没有」）。
    $matched = 0;
    foreach ($out as $m) {
        if ($m['multiplier'] !== null) {
            $matched++;
        }
    }
    return [
        'ok'        => true,
        'models'    => $out,
        'url'       => (string)($probe['url'] ?? ''),
        'error'     => '',
        'count'     => count($out),
        'fallback'  => true,
        'matched'   => $matched,
        'message'   => '这是内置参考名单（' . count($out) . ' 个，其中 ' . $matched
            . ' 个从倍率注册表匹配到倍率），**不一定等于你账号在 IDE 里的目录**；'
            . '要拿到真实目录与档位声明，请上传桌面端的 state.vscdb',
    ];
}
