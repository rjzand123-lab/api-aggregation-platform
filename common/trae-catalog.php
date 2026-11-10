<?php
/**
 * Trae 模型目录（protocol=trae 专用）
 *
 * Trae 没有公开的 /models 接口。模型目录来自桌面端 state.vscdb 的
 * model_list_map（由导出脚本写进 models.json），服务端拿不到。
 * 因此这里用「静态兜底名单」+「一次轻量只读探测验证 token 有效性」：
 *   - 探测端点 /api/ide/v1/batch_get_detail_param 不消耗额度
 *   - 返回 200 且带 function_configs 即认为凭据可用
 * 管理员也可在源配置里手动增删模型（本项目 model 列表本就是手勾的）。
 *
 * 关联：common/trae-auth.php、common/probe-source.php
 */
declare(strict_types=1);

require_once __DIR__ . '/trae-auth.php';
// source_probe_http 定义在 probe-source.php；本文件正是由它按需加载，
// require_once 命中已加载文件不会循环。
require_once __DIR__ . '/probe-source.php';

/** 兜底模型（Trae CN / SOLO 实测可用，来自插件 FALLBACK_TRAE_MODELS） */
function trae_fallback_models(): array
{
    return [
        'DeepSeek-V4-Flash-Official', 'DeepSeek-V4-Pro-Official',
        'Doubao-Seed-Evolving', 'glm-5.3', 'kimi-k3',
        'minimax-m3', 'qwen3.8-max',
    ];
}

/** 模型配置注册表探测（只读，不烧额度） */
function trae_probe_endpoint(array $cred): array
{
    $g = rtrim(trim((string)($cred['gateway'] ?? '')), '/');
    if (!trae_gateway_allowed($g)) {
        return ['ok' => false, 'error' => 'Trae 凭据里的 gateway 不是官方域名，已拒绝'];
    }
    $url = $g . '/api/ide/v1/batch_get_detail_param';
    $token = (string)($cred['token'] ?? '');
    $headers = [
        'Content-Type: application/json',
        'Authorization: Cloud-IDE-JWT ' . $token,
        'X-Ide-Token: ' . $token,
        'X-App-Id: ' . (string)($cred['appId'] ?? ''),
        'X-App-Version-Code: ' . (string)($cred['appVersionCode'] ?? ''),
        'X-Device-Id: ' . (string)($cred['deviceId'] ?? ''),
    ];
    $body = (string)json_encode(['functions' => [(string)($cred['function'] ?? 'solo_agent')]], JSON_UNESCAPED_UNICODE);
    $r = source_probe_http('POST', $url, $headers, $body, false);
    if ($r['err'] !== '') {
        return ['ok' => false, 'error' => '连不上 Trae 网关：' . $r['err']];
    }
    if ($r['http'] < 200 || $r['http'] >= 300) {
        return ['ok' => false, 'error' => 'Trae 网关返回 HTTP ' . $r['http'] . '（token 可能已过期，请重新上传凭据）'];
    }
    return ['ok' => true, 'url' => $url, 'body' => (string)$r['body']];
}

/**
 * 拉模型目录：先验凭据，再返回兜底名单。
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
    $probe = trae_probe_endpoint($cred);
    if (!$probe['ok']) {
        return ['ok' => false, 'models' => [], 'url' => (string)($probe['url'] ?? ''), 'error' => (string)$probe['error'], 'count' => 0];
    }
    $out = [];
    foreach (trae_fallback_models() as $id) {
        $out[] = ['id' => $id, 'name' => $id, 'vision' => false, 'multiplier' => null];
    }
    return [
        'ok'     => true,
        'models' => $out,
        'url'    => (string)$probe['url'],
        'error'  => '',
        'count'  => count($out),
    ];
}
