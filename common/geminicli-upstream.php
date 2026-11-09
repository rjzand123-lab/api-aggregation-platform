<?php
/**
 * Gemini CLI 请求构造（protocol=gemini-cli 专用）
 *
 * 上游是 Code Assist 私有 JSON，不是 OpenAI / Gemini 公开协议：
 *   POST {CODE_ASSIST}/v1internal:generateContent            （非流式）
 *   POST {CODE_ASSIST}/v1internal:streamGenerateContent?alt=sse（流式）
 *   body {model, project, request:{contents, systemInstruction?, generationConfig?, tools?}}
 * 响应统一包在 `response` 字段里（解析见 common/geminicli-response.php）。
 *
 * 身份头照抄参考实现：User-Agent: GeminiCLI/0.31.0/{model} ({platform}; {arch})
 * + X-Goog-Api-Client: google-genai-sdk/1.41.0 gl-node/v22.19.0。
 *
 * 关联：common/geminicli-token.php、common/geminicli-project.php、
 *       common/geminicli-messages.php、common/geminicli-tools.php、
 *       common/geminicli-response.php、common/proxy-upstream.php（分派）
 */
declare(strict_types=1);

require_once __DIR__ . '/geminicli-token.php';
require_once __DIR__ . '/geminicli-project.php';
require_once __DIR__ . '/geminicli-messages.php';
require_once __DIR__ . '/geminicli-tools.php';

/**
 * 推理端点：base_url 可覆盖（末尾 :action 由 stream 决定），缺省走 Code Assist。
 * base_url 里的 `:generateContent` / `:streamGenerateContent` 与 ?alt= 会被归一重建，
 * 避免管理员粘错动作或重复 alt 参数。
 */
function geminicli_endpoint(array $source, bool $stream): string
{
    $base = trim((string)($source['base_url'] ?? ''));
    if ($base === '') {
        $base = GEMINI_CODE_ASSIST . '/' . GEMINI_API_VERSION;
    }
    $base = (string)preg_replace('/[?#].*$/', '', $base);
    $base = (string)preg_replace('/:(generateContent|streamGenerateContent)$/', '', $base);
    $base = rtrim($base, '/');
    $action = $stream ? 'streamGenerateContent' : 'generateContent';
    return $base . ':' . $action . ($stream ? '?alt=sse' : '');
}

/** 伪装平台串（参考实现用 os.platform/os.arch；这里按 PHP 环境推出等价值） */
function geminicli_platform(): string
{
    $os = strtolower(PHP_OS_FAMILY);
    if ($os === 'windows') {
        $os = 'win32';
    } elseif ($os === 'darwin') {
        $os = 'darwin';
    } else {
        $os = 'linux';
    }
    $arch = strtolower(php_uname('m'));
    $arch = in_array($arch, ['x86_64', 'amd64', 'x64'], true) ? 'x64' : $arch;
    return $os . '; ' . $arch;
}

/** 上游请求头（源自定义头由 merge_extra_headers 统一追加） */
function geminicli_api_headers(array $cred, string $model): array
{
    return [
        'Content-Type: application/json',
        'Accept: application/json',
        'Authorization: Bearer ' . (string)($cred['accessToken'] ?? ''),
        'User-Agent: GeminiCLI/' . GEMINI_CLI_VERSION . '/' . ($model !== '' ? $model : 'unknown')
            . ' (' . geminicli_platform() . ')',
        'X-Goog-Api-Client: ' . GEMINI_API_CLIENT,
    ];
}

/** OpenAI 采样参数 → Gemini generationConfig（只映射语义等价项，不做猜测性补全） */
function geminicli_generation_config(array $body): array
{
    $cfg = [];
    if (is_numeric($body['temperature'] ?? null)) {
        $cfg['temperature'] = (float)$body['temperature'];
    }
    if (is_numeric($body['top_p'] ?? null)) {
        $cfg['topP'] = (float)$body['top_p'];
    }
    $max = $body['max_completion_tokens'] ?? $body['max_tokens'] ?? null;
    if (is_numeric($max) && (int)$max > 0) {
        $cfg['maxOutputTokens'] = (int)$max;
    }
    $stop = $body['stop'] ?? null;
    if (is_string($stop) && $stop !== '') {
        $cfg['stopSequences'] = [$stop];
    } elseif (is_array($stop)) {
        $seq = array_values(array_filter($stop, 'is_string'));
        if (count($seq) > 0) {
            $cfg['stopSequences'] = $seq;
        }
    }
    return $cfg;
}

/**
 * 反代分派入口：解析凭据（必要时续期）→ 发现项目号 → 构造请求。
 * 返回位置数组 [url, headers, payload]，让所有渠道共用的 proxy-upstream.php
 * 只多一段 4 行的分支，而不是把这段流程复制进去。
 * @return array{0:string,1:array<int,string>,2:string}
 * @throws RuntimeException 凭据 / 项目号 / 模型缺失
 */
function geminicli_prepare_request(array $source, string $plainKey, array $body, bool $stream): array
{
    $keyId = (int)($source['_key_id'] ?? 0);
    $useProxy = !empty($source['use_proxy']);
    $cred = geminicli_resolve_credential($plainKey, $keyId, $useProxy);
    if ($cred === null || (string)($cred['accessToken'] ?? '') === '') {
        throw new RuntimeException('Gemini CLI 渠道凭据不可用：缺少 access_token，请重新粘贴 oauth_creds.json');
    }
    $proj = geminicli_ensure_project($cred, $keyId, $useProxy);
    if (!$proj['ok']) {
        throw new RuntimeException('Gemini CLI 渠道' . $proj['error']);
    }
    $cred['projectId'] = $proj['project'];
    $built = geminicli_build_request($source, $cred, $body, $stream);
    return [$built['url'], $built['headers'], $built['payload']];
}

/**
 * 构造 Code Assist 请求。
 * @return array{url:string,headers:array<int,string>,payload:string}
 * @throws RuntimeException 缺模型 / 缺项目号
 */
function geminicli_build_request(array $source, array $cred, array $body, bool $stream): array
{
    $model = trim((string)($body['model'] ?? ''));
    $project = trim((string)($cred['projectId'] ?? ''));
    if ($model === '') {
        throw new RuntimeException('缺少模型名');
    }
    if ($project === '') {
        throw new RuntimeException('Gemini CLI 渠道缺少项目号：loadCodeAssist 未能发现 cloudaicompanionProject');
    }
    $conv = geminicli_messages_to_contents(is_array($body['messages'] ?? null) ? $body['messages'] : []);
    if (count($conv['contents']) === 0) {
        throw new RuntimeException('Gemini CLI 渠道请求缺少可用消息内容');
    }
    $request = ['contents' => $conv['contents']];
    if ($conv['systemInstruction'] !== null) {
        $request['systemInstruction'] = $conv['systemInstruction'];
    }
    $cfg = geminicli_generation_config($body);
    if (count($cfg) > 0) {
        $request['generationConfig'] = $cfg;
    }
    $tools = geminicli_tool_declarations($body['tools'] ?? null);
    if ($tools !== null) {
        $request['tools'] = $tools;
    }
    return [
        'url'     => geminicli_endpoint($source, $stream),
        'headers' => geminicli_api_headers($cred, $model),
        'payload' => (string)json_encode(
            ['model' => $model, 'project' => $project, 'request' => $request],
            JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES
        ),
    ];
}
