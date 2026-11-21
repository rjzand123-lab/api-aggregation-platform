<?php
/**
 * Trae 对话上游：请求构造（protocol=trae 专用）
 *
 * 上游是 Trae 客户端私有协议，不是 OpenAI /chat/completions：
 *   POST {gateway}/api/agent/v3/llm_utils_chat
 *   Authorization: Cloud-IDE-JWT <token>  +  x-ide-token: <token>
 *   请求体 {app_id, app_version_code, function, model_name, messages, stream:true, ...}
 * 响应恒为 HTTP 200 + SSE 事件流（event: output / token_usage / error / done），
 * 解析见 common/trae-stream.php。
 *
 * 关键坑（来自 DSH 插件实测，逐条照抄）：
 *   - 带 tools 时模型才走结构化 tool_calls；不带会自造 <|FunctionCallBegin|> 标记
 *   - custom_model.config_source 必须是数字 1（字符串会被静默降级）
 *   - 上游 error 事件可能只发一半就断流，必须由 stream 层补可见提示
 *
 * 关联：common/trae-auth.php（凭据/网关白名单）、common/trae-trim.php（上下文裁剪）、
 *       common/trae-messages.php（消息形状转换）、common/trae-effort.php（思考档位映射）、
 *       common/trae-stream.php（SSE 解析）、common/proxy-upstream.php（调用方）。
 * 拆分说明：消息转换与档位映射原在本文件，因超 200 行硬上限按职责拆出。
 */
declare(strict_types=1);

require_once __DIR__ . '/request_helpers.php';

require_once __DIR__ . '/trae-auth.php';
require_once __DIR__ . '/trae-trim.php';
require_once __DIR__ . '/trae-messages.php';
require_once __DIR__ . '/trae-effort.php';

/** 推理端点（gateway 来自凭据，经主机白名单校验） */
function trae_chat_endpoint(array $cred): string
{
    $g = rtrim(trim((string)($cred['gateway'] ?? '')), '/');
    if (!trae_gateway_allowed($g)) {
        throw new RuntimeException('Trae 凭据里的 gateway 不是官方域名，已拒绝（安全策略）');
    }
    return $g . '/api/agent/v3/llm_utils_chat';
}

/**
 * 读取当前模型的思考档位声明（model_meta.effort_json）。
 *
 * 注意名称口径：model_meta 按「目录写法」存（models[] 里的名字），
 * 而这里拿到的是**已映射后的上游名**（request-prep 已过 source_map_model），
 * 两者可能不同（如目录 deepseek-v4-flash ↔ 上游 DeepSeek-V4-Flash）。
 * 所以同时用「上游名」和「反查 model_map 得到的目录名」各查一次，取到即用；
 * 查不到返回空串，调用方回退静态映射。
 */
function trae_model_effort_json(array $source, string $upstreamModel): string
{
    $sid = (int)($source['id'] ?? 0);
    if ($sid <= 0 || $upstreamModel === '') {
        return '';
    }
    $candidates = [$upstreamModel];
    $map = json_decode((string)($source['model_map'] ?? ''), true);
    if (is_array($map)) {
        // 一个上游名可能对应多个目录写法（如 deepseek-v4-flash 与 deepseek-flash 都映射到
        // DeepSeek-V4-Flash），所以这里收集**全部**同名目录写法，不能只用 array_flip（会只剩一个）
        foreach ($map as $alias => $upstream) {
            if ((string)$upstream === $upstreamModel) {
                $candidates[] = (string)$alias;
            }
        }
    }
    $candidates = array_values(array_unique(array_filter($candidates, static fn($s) => $s !== '')));
    if ($candidates === []) {
        return '';
    }
    $in = implode(',', array_fill(0, count($candidates), '?'));
    try {
        $stmt = db()->prepare("SELECT effort_json FROM model_meta WHERE source_id = ? AND model_id IN ($in) AND effort_json IS NOT NULL AND effort_json <> '' LIMIT 1");
        $stmt->execute(array_merge([$sid], $candidates));
        $v = $stmt->fetchColumn();
        return is_string($v) ? $v : '';
    } catch (\Throwable $e) {
        // 列还没迁移 / 查询失败：当作未声明，回退静态映射，不影响请求
        return '';
    }
}

/** tool.parameters → Trae 要求的 JSON 字符串（空 schema 一律 '{}'） */
function trae_tool_parameters(mixed $p): string
{
    if (is_string($p)) {
        return trim($p) === '' ? '{}' : $p;
    }
    if ($p instanceof stdClass) {
        return '{}';
    }
    if (!is_array($p) || $p === []) {
        return '{}';
    }
    return (string)json_encode($p, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES);
}

/**
 * 构造 Trae 请求。
 * @return array{url:string,headers:array<int,string>,payload:string}
 * @throws RuntimeException 凭据/模型缺失
 */
function trae_build_request(array $source, array $cred, array $body, bool $stream): array
{
    $err = trae_credential_error($cred);
    if ($err !== '') {
        throw new RuntimeException($err);
    }
    $model = trim((string)($body['model'] ?? ''));
    if ($model === '') {
        throw new RuntimeException('缺少模型名');
    }
    // 上下文预算：超出上游窗口会把整条请求打成 4026「上下文超限」，
    // 先按 api_sources.context_budget_chars 裁剪（0=不裁剪，见 common/trae-trim.php）
    $budget = (int)($source['context_budget_chars'] ?? 0);
    $msgs = is_array($body['messages'] ?? null) ? $body['messages'] : [];
    $payload = [
        'app_id'           => (string)($cred['appId'] ?? ''),
        'app_version_code' => (int)($cred['appVersionCode'] ?? 1238630385922),
        'function'         => trim((string)($cred['function'] ?? 'solo_agent')),
        'model_name'       => $model,
        'messages'         => trae_messages(trae_trim_messages($msgs, $budget)),
        'stream'           => true, // 上游恒为 SSE，非流式由 stream 层聚合
    ];
    if (isset($body['max_tokens']) && (int)$body['max_tokens'] > 0) {
        $payload['max_tokens'] = (int)$body['max_tokens'];
    }
    if (!empty($body['tools']) && is_array($body['tools'])) {
        // Trae 的 tools[].function.parameters 必须是 **JSON 字符串**：OpenAI 客户端
        // 传的是对象，原样发会被上游 400
        // （cannot unmarshal object into ... FunctionDefinition.tools.function.parameters of type string）。
        $tools = [];
        foreach ($body['tools'] as $t) {
            if (!is_array($t)) {
                continue;
            }
            $fn = is_array($t['function'] ?? null) ? $t['function'] : null;
            // parameters 三种形态都要转成 JSON 字符串：非空 schema(数组)、空 schema(对象 `{}`)、
            // 已经是字符串（客户端直接传 schema 文本）。漏掉对象形态会让上游 400
            // （cannot unmarshal object into ... parameters of type string）。
            if ($fn !== null && array_key_exists('parameters', $fn)) {
                $fn['parameters'] = trae_tool_parameters($fn['parameters']);
            }
            if ($fn !== null) {
                $t['function'] = $fn;
            }
            $tools[] = $t;
        }
        $payload['tools'] = $tools;
        if (isset($body['tool_choice']) && is_string($body['tool_choice']) && $body['tool_choice'] !== '') {
            $payload['tool_choice'] = $body['tool_choice'];
        }
    }
    // 思考档位：挂在 custom_model 里，config_source 必须是数字 1。
    // 档位值必须映射到 Trae 线上拼写（light/high/extra_high），否则上游静默忽略。
    $rawEffort = $body['reasoning_effort'] ?? ($body['reasoning'] ?? null);
    if (is_array($rawEffort)) {
        $rawEffort = null; // Trae 不认对象形态
    }
    // 档位解析：优先用该模型声明的档位（IDE 快照导入/手工填写），
    // 未声明时 trae_effort_resolve 内部回退静态映射，行为与改造前一致。
    $effort = trae_effort_resolve(
        trae_model_effort_json($source, $model),
        (string)($cred['function'] ?? ''),
        is_string($rawEffort) ? $rawEffort : null
    );
    if ($effort !== null) {
        $payload['custom_model'] = [
            'provider'                     => '',
            'is_preset'                    => true,
            'config_name'                  => $model,
            'config_source'                => 1,
            'model_name'                   => $model,
            'display_model_name'           => $model,
            'use_remote_service'           => true,
            'multimodal'                   => false,
            'reasoning_effort_level'       => $effort,
            'prompt_max_tokens'            => null,
            'toolcall_history_max_tokens' => null,
            'extra_config'                 => null,
            'persist_meta'                 => null,
        ];
    }
    $token = (string)($cred['token'] ?? '');
    return [
        'url'     => trae_chat_endpoint($cred),
        'headers' => [
            'Content-Type: application/json',
            'Authorization: Cloud-IDE-JWT ' . $token,
            'x-ide-token: ' . $token,
            'Accept: text/event-stream',
        ],
        'payload' => json_encode_body($payload), // 非法 UTF-8 兜底，避免发出空 body
    ];
}
