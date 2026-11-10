<?php
/**
 * 源级探测：后台/用户端「测试连接」「从 API 获取模型」共用
 * 语义与 forward_request 严格对齐：URL 用 base_url 原样，请求头/请求体按 source.protocol 分派，
 * 响应一律归一为 chat 形状（Anthropic 源的 usage/错误体也能按同一套逻辑展示）
 */
declare(strict_types=1);

require_once __DIR__ . '/source-models.php';

require_once __DIR__ . '/probe.php';
require_once __DIR__ . '/proxy-upstream.php';

/** 直接 cURL 探测（不复用 api_probe_request：它会无条件塞 Authorization 头，与 x-api-key 冲突） */
function source_probe_http(string $method, string $url, array $headers, ?string $payload, bool $useProxy): array
{
    $ch = curl_init($url);
    $opts = [
        CURLOPT_RETURNTRANSFER => true,
        CURLOPT_CONNECTTIMEOUT => 5,
        CURLOPT_TIMEOUT        => 20,
        CURLOPT_HTTPHEADER     => array_merge($headers, ['User-Agent: api-gateway/1.0 (probe)']),
    ];
    if ($method === 'POST') {
        $opts[CURLOPT_POST] = true;
        $opts[CURLOPT_POSTFIELDS] = (string)$payload;
    }
    curl_setopt_array($ch, $opts);
    if ($useProxy) {
        curl_apply_proxy($ch, ['use_proxy' => 1]);
    }
    $body = curl_exec($ch);
    $http = (int)curl_getinfo($ch, CURLINFO_RESPONSE_CODE);
    $err = curl_error($ch);
    $ms   = (int)round(curl_getinfo($ch, CURLINFO_TOTAL_TIME) * 1000);
    curl_close($ch);
    return ['http' => $http, 'body' => is_string($body) ? $body : '', 'err' => $err, 'ms' => $ms];
}

/** 由「上游完整请求URL」推导模型列表地址：.../v1/chat/completions → .../v1/models */
function source_models_url(string $baseUrl): string
{
    $url = rtrim($baseUrl, '/');
    $mUrl = (string)preg_replace('#/(chat/completions|responses|messages)$#', '/models', $url);
    if ($mUrl === $url && strpos($url, '/models') === false) {
        $mUrl = $url . '/models';
    }
    return $mUrl;
}

/** 取该源第一个已配置模型作为探测样本；未配置模型返回空串 */
function source_probe_model(array $source): string
{
    $models = json_decode((string)($source['models'] ?? ''), true);
    $first = is_array($models) ? reset($models) : false;
    return is_string($first) ? $first : '';
}

/**
 * 测试连接：发一条 1 token 的最小对话请求。
 * @return array{ok:bool,usage:array|null,error:string,model:string,ms:int}
 */
function source_probe_test(array $source, string $key): array
{
    $model = source_probe_model($source);
    if ($model === '') {
        return ['ok' => false, 'usage' => null, 'error' => '该源未配置模型', 'model' => '', 'ms' => 0];
    }
    // 最小对话测试。不带 max_tokens：OpenAI 兼容上游用各自默认值——显式 max_tokens=1 会被
    // o1/推理类模型拒绝（或不支持该参数），部分模型还有最小上限校验；Anthropic 协议由
    // chat_request_to_anthropic 缺省补 4096。回复仅几个 token，成本可忽略。
    // 探针发的模型名也要走一次 model_map：反代源库里存的是目录规范名
    // （deepseek-v4-flash），上游要的是原始写法（DeepSeek-V4-Flash），
    // 不映射会被上游当未知模型拒绝（表现为「测试连接 HTTP 400」）。
    $upstreamModel = source_map_model($source, $model);
    $body = ['model' => $upstreamModel, 'messages' => [['role' => 'user', 'content' => 'hi']]];
    $up = upstream_build_request($source, $key, $body, false);
    $r = source_probe_http('POST', $up['url'], $up['headers'], $up['payload'], !empty($source['use_proxy']));
    if ($r['err'] !== '') {
        return ['ok' => false, 'usage' => null, 'error' => '请求失败：' . $r['err'], 'model' => $model, 'ms' => $r['ms']];
    }
    if ($r['http'] < 200 || $r['http'] >= 300) {
        $raw = upstream_response_to_chat($source, $r['body']);
        return ['ok' => false, 'usage' => null, 'error' => 'HTTP ' . $r['http'] . '：' . api_probe_err($raw, '上游返回错误'), 'model' => $model, 'ms' => $r['ms']];
    }
    $j = json_decode(upstream_response_to_chat($source, $r['body']), true);
    // 上游「HTTP 200 + 错误信封」不能当连接正常：iFlow 的无效 Key、Trae/WorkBuddy 的
    // SSE error 事件（如限流 4011）都会被聚合层归一成 {error:{message}}，统一在这里拦。
    if (is_array($j) && isset($j['error']['message'])) {
        return ['ok' => false, 'usage' => null, 'error' => '测试失败：' . (string)$j['error']['message'], 'model' => $model, 'ms' => $r['ms']];
    }
    return ['ok' => true, 'usage' => is_array($j) && is_array($j['usage'] ?? null) ? $j['usage'] : null, 'error' => '', 'model' => $model, 'ms' => $r['ms']];
}

/**
 * 从上游拉模型列表（OpenAI 与 Anthropic 的 GET /models 都用 data[] 形状，仅鉴权头不同）。
 * @return array{ok:bool,models:array,url:string,error:string}
 */
function source_probe_models(array $source, string $key): array
{
    // WorkBuddy 的模型目录与 chat 路径无关（/console/enterprises/personal/models），
    // 且返回形状是 data.models[] 而非标准 data[]，单独走一条路径。
    if (upstream_is_workbuddy($source)) {
        require_once __DIR__ . '/workbuddy-catalog.php';
        return workbuddy_probe_models($source, $key);
    }
    // Qoder 的目录在网关平面（COSY 签名 + Encode=1），与 chat 路径无关，单独一条路径。
    if (upstream_is_qoder($source)) {
        require_once __DIR__ . '/qoder-catalog.php';
        return qoder_probe_models($source, $key, (int)($source['_key_id'] ?? 0));
    }
    // Qwen Code 的模型目录是固定列表（官方 CLI 也没有 /models 接口），不联网。
    if (upstream_is_qwencode($source)) {
        require_once __DIR__ . '/qwencode-catalog.php';
        return qwen_probe_models($source, $key, (int)($source['_key_id'] ?? 0));
    }
    if (upstream_is_iflow($source)) { require_once __DIR__ . '/iflow-catalog.php'; return iflow_probe_models($source, $key); } // 静态目录，不联网
    // Kiro 的目录同样是静态兜底（runtime 端点不提供 ListAvailableModels），但会做一次 profile 校验
    if (upstream_is_kiro($source)) {
        require_once __DIR__ . '/kiro-catalog.php';
        return kiro_probe_models($source, $key, (int)($source['_key_id'] ?? 0));
    }
    // Gemini CLI 的目录是静态列表（Code Assist 无公开 /models），但会先续期 + 项目发现做连通性校验
    if (upstream_is_geminicli($source)) {
        require_once __DIR__ . '/geminicli-catalog.php';
        return geminicli_probe_models($source, $key, (int)($source['_key_id'] ?? 0));
    }
    // Trae 无公开 /models：静态兜底名单 + 一次只读探测验证凭据有效性
    if (upstream_is_trae($source)) {
        require_once __DIR__ . '/trae-catalog.php';
        return trae_probe_models($source, $key);
    }
    $url = source_models_url((string)$source['base_url']);
    $headers = upstream_is_anthropic($source)
        ? anthropic_upstream_headers($key)
        : ['Content-Type: application/json', 'Authorization: Bearer ' . $key];
    $headers = merge_extra_headers($headers, (string)($source['extra_headers'] ?? ''));
    $r = source_probe_http('GET', $url, $headers, null, !empty($source['use_proxy']));
    if ($r['err'] !== '') {
        return ['ok' => false, 'models' => [], 'url' => $url, 'error' => '请求失败：' . $r['err']];
    }
    if ($r['http'] < 200 || $r['http'] >= 300) {
        return ['ok' => false, 'models' => [], 'url' => $url, 'error' => 'HTTP ' . $r['http'] . '：' . api_probe_err($r['body'], '无法获取模型列表（该上游可能不支持 /models 接口）')];
    }
    $j = json_decode($r['body'], true);
    $list = is_array($j) ? ($j['data'] ?? null) : null;
    if (!is_array($list)) {
        return ['ok' => false, 'models' => [], 'url' => $url, 'error' => '响应不是可解析的模型列表（无 data 数组）'];
    }
    $out = [];
    foreach ($list as $m) {
        $id = is_array($m) ? (string)($m['id'] ?? '') : (is_string($m) ? $m : '');
        if ($id === '') {
            continue;
        }
        // 视觉能力只信上游权威字段 input_modalities（含 image 即支持图片输入，如
        // sensenova-6.8-flash-lite 的 [text,image]）。字段缺失/非数组时一律不勾——
        // 不按模型名猜测，避免"勾了但上游实际不支持图片"的误导。
        $mods = is_array($m) && is_array($m['input_modalities'] ?? null) ? $m['input_modalities'] : null;
        $out[] = ['id' => $id, 'vision' => $mods !== null && in_array('image', $mods, true)];
    }
    return ['ok' => true, 'models' => $out, 'url' => $url, 'error' => ''];
}
