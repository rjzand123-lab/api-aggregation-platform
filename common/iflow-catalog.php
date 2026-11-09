<?php
/**
 * iFlow（心流）模型目录（protocol=iflow 专用）
 *
 * 报告 3.5：iFlow 没有给 API Key 的稳定 /models 目录，官方 CLI 用固定模型表，
 * 因此 source_probe_models 走本文件的静态目录、不联网；后台「测试连接」另走
 * iflow_remote_models() 打一次 GET /v1/models，端点不存在时退化回静态表。
 *
 * 能力标注只按报告与模型自身公开定位，不按名称臆测：
 *   · 视觉 vision：仅 qwen3-vl-plus
 *   · 思考 reasoning：glm-4.6 / deepseek-r1（报告明确要求注入 thinking 参数），
 *     qwen3-max 为混合思考旗舰；具体注入字段待真实 Key 实测（见 upstream TODO）
 *
 * 关联：common/iflow-auth.php（凭据解析）、common/probe-source.php（探测分派）、
 *       api/admin-routes/iflow.php（iflow_probe 路由）
 */
declare(strict_types=1);

require_once __DIR__ . '/iflow-auth.php';

/**
 * 固定模型表（报告 3.5 给出的首批清单）。
 * @return array<int,array{id:string,name:string,vision:bool,reasoning:bool,note:string}>
 */
function iflow_catalog_models(): array
{
    return [
        ['id' => 'iflow-rome-30ba3b', 'name' => 'iflow-rome-30ba3b', 'vision' => false, 'reasoning' => false,
            'note' => 'iFlow 自有 Rome 模型（默认目录项，能力未实测）'],
        ['id' => 'qwen3-coder-plus', 'name' => 'qwen3-coder-plus', 'vision' => false, 'reasoning' => false,
            'note' => '通义千问 3 编码增强版'],
        ['id' => 'qwen3-max', 'name' => 'qwen3-max', 'vision' => false, 'reasoning' => true,
            'note' => '通义千问 3 旗舰，支持思考模式（字段待实测）'],
        ['id' => 'qwen3-vl-plus', 'name' => 'qwen3-vl-plus', 'vision' => true, 'reasoning' => false,
            'note' => '通义千问 3 视觉增强版（图片输入）'],
        ['id' => 'glm-4.6', 'name' => 'glm-4.6', 'vision' => false, 'reasoning' => true,
            'note' => '智谱 GLM-4.6；报告提示需注入 thinking 参数（TODO）'],
        ['id' => 'deepseek-r1', 'name' => 'deepseek-r1', 'vision' => false, 'reasoning' => true,
            'note' => 'DeepSeek R1 推理模型；报告提示需注入 thinking 参数（TODO）'],
    ];
}

/** 静态目录结果（source=static：明确告诉后台这不是上游权威列表） */
function iflow_static_result(string $note = ''): array
{
    $models = iflow_catalog_models();
    return [
        'ok' => true, 'models' => $models, 'url' => IFLOW_MODELS_URL,
        'error' => $note, 'count' => count($models), 'source' => 'static',
    ];
}

/**
 * 「从 API 获取模型」入口（source_probe_models 的 iflow 分支）：不联网。
 * 仍校验凭据：Key 坏了要立刻在后台报错，而不是等转发时 401。
 *
 * @return array{ok:bool,models:array,url:string,error:string,count:int,source:string}
 */
function iflow_probe_models(array $source, string $key): array
{
    $base = trim((string)($source['base_url'] ?? ''));
    $url  = $base !== '' ? $base : IFLOW_DEFAULT_CHAT_URL;
    if (iflow_parse_credential($key) === null) {
        return ['ok' => false, 'models' => [], 'url' => $url, 'count' => 0, 'source' => 'static',
            'error' => '凭据无法解析：请填写 iFlow API Key（裸 Key 或 {"apiKey":"..."} JSON）'];
    }
    $models = iflow_catalog_models();
    return ['ok' => true, 'models' => $models, 'url' => $url, 'error' => '',
        'count' => count($models), 'source' => 'static'];
}

/** 提取上游错误文案（不依赖 probe-util，CLI 单独加载本文件也能用） */
function iflow_upstream_error(string $body, int $http): string
{
    $j = json_decode($body, true);
    $msg = '';
    if (is_array($j)) {
        if (isset($j['error']['message'])) {
            $msg = (string)$j['error']['message'];
        } elseif (isset($j['error']) && is_string($j['error'])) {
            $msg = $j['error'];
        } elseif (isset($j['message'])) {
            $msg = (string)$j['message'];
        }
    }
    if ($msg === '') {
        $trim = trim($body);
        $msg = $trim === '' ? '上游返回空响应' : mb_substr($trim, 0, 200, 'UTF-8');
    }
    return 'iFlow 校验失败（HTTP ' . $http . '）：' . $msg;
}

/** 归一上游 data[]：只认 id，视觉只信 input_modalities（不按模型名猜） */
function iflow_normalize_remote(array $list): array
{
    $out = [];
    foreach ($list as $m) {
        $id = is_array($m) ? trim((string)($m['id'] ?? '')) : (is_string($m) ? trim($m) : '');
        if ($id === '') {
            continue;
        }
        $mods = is_array($m) && is_array($m['input_modalities'] ?? null) ? $m['input_modalities'] : null;
        $out[] = ['id' => $id, 'name' => $id, 'vision' => $mods !== null && in_array('image', $mods, true)];
    }
    return $out;
}

/**
 * 解析 /v1/models 响应。
 * 实测上游错误信封是 HTTP 200 + {"status":"434","msg":"Invalid apiKey..."}，
 * 因此 2xx 也必须先识别信封，否则会把坏 Key 当成成功。
 * @return array{ok:bool,models:array,error:string,fallback?:bool}
 */
function iflow_remote_payload(string $raw): array
{
    $j = json_decode($raw, true);
    if (is_array($j) && isset($j['status'], $j['msg']) && !isset($j['data'])) {
        return ['ok' => false, 'models' => [], 'error' => 'iFlow 校验失败（status='
            . (string)$j['status'] . '）：' . (string)$j['msg']];
    }
    $list = is_array($j) ? ($j['data'] ?? null) : null;
    if (!is_array($list)) {
        return ['ok' => false, 'models' => [], 'fallback' => true,
            'error' => '上游 /v1/models 响应不是标准 data[]，已回退固定模型列表'];
    }
    $models = iflow_normalize_remote($list);
    if (!$models) {
        return ['ok' => false, 'models' => [], 'fallback' => true,
            'error' => '上游 /v1/models 未返回任何模型，已回退固定模型列表'];
    }
    return ['ok' => true, 'models' => $models, 'error' => ''];
}

/**
 * 用给定 Key 打一次 GET /v1/models。
 * 仅当端点不存在（404/405）或响应不是标准 data[] 时退化静态表，标 source=static；
 * 401/403/5xx/网络错误一律报错——不能拿静态表掩盖无效 Key。
 *
 * @return array{ok:bool,models:array,url:string,error:string,count:int,source:string}
 */
function iflow_remote_models(string $apiKey, bool $useProxy = false): array
{
    $ch = curl_init(IFLOW_MODELS_URL);
    curl_setopt_array($ch, [
        CURLOPT_RETURNTRANSFER => true, CURLOPT_CONNECTTIMEOUT => 6, CURLOPT_TIMEOUT => 20,
        CURLOPT_FOLLOWLOCATION => false,
        CURLOPT_HTTPHEADER     => [
            'Authorization: Bearer ' . $apiKey,
            'Accept: application/json',
            'User-Agent: ' . IFLOW_USER_AGENT,
        ],
    ]);
    if ($useProxy && function_exists('curl_apply_proxy')) {
        curl_apply_proxy($ch, ['use_proxy' => 1]);
    }
    $raw  = curl_exec($ch);
    $http = (int)curl_getinfo($ch, CURLINFO_RESPONSE_CODE);
    $err  = (string)curl_error($ch);
    curl_close($ch);
    if ($err !== '') {
        return ['ok' => false, 'models' => [], 'url' => IFLOW_MODELS_URL, 'count' => 0, 'source' => 'static',
            'error' => '请求 iFlow 模型列表失败：' . $err . '（请检查服务器出网/代理设置）'];
    }
    if ($http === 404 || $http === 405) {
        return iflow_static_result('上游未提供 /v1/models 端点，已回退固定模型列表');
    }
    if ($http < 200 || $http >= 300) {
        return ['ok' => false, 'models' => [], 'url' => IFLOW_MODELS_URL, 'count' => 0, 'source' => 'static',
            'error' => iflow_upstream_error((string)$raw, $http)];
    }
    $p = iflow_remote_payload((string)$raw);
    if (!empty($p['fallback'])) {
        return iflow_static_result((string)$p['error']);
    }
    if (!$p['ok']) {
        return ['ok' => false, 'models' => [], 'url' => IFLOW_MODELS_URL, 'count' => 0, 'source' => 'static',
            'error' => (string)$p['error']];
    }
    return ['ok' => true, 'models' => $p['models'], 'url' => IFLOW_MODELS_URL, 'error' => '',
        'count' => count($p['models']), 'source' => 'upstream'];
}
