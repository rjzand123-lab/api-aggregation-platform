<?php
/**
 * 请求预处理：tools 归一化、参数优化、多模态守卫
 */
declare(strict_types=1);

require_once __DIR__ . '/../common/proxy.php';
require_once __DIR__ . '/../common/thinking-mode.php';

function prepare_upstream_request(array $body, array $source, string $model, ?int $keyType, ?int $userId, bool $hasMultimodal): array
{
    // 按源映射模型名
    $upstreamModel = source_map_model($source, $model);
    $upstreamBody = $body;
    $upstreamBody['model'] = $upstreamModel;
    
    // tools 归一化
    $toolsNorm = normalize_tools($upstreamBody['tools'] ?? null);
    if ($toolsNorm === null) {
        unset($upstreamBody['tools']);
    } else {
        $upstreamBody['tools'] = $toolsNorm;
    }
    
    // reasoning_effort 归一化
    //
    // 反代渠道（workbuddy / trae）必须**原样透传**：上游各自定义档位
    // （workbuddy 用 low/medium/high/xhigh/max；trae 用 light/high/extra_high），
    // 而下面的通用归一化表会把 max 改写成 xhigh、把表外取值（如 trae 的
    // light / extra_high）直接删掉——那样「档位实测」测出来的档位在真实请求里
    // 传不过去，用户选了档位等于没选。这里只做类型规整，不删不改；
    // 具体到上游线上值的映射由各渠道自己的 build_request 负责。
    $upProto = strtolower(trim((string)($source['protocol'] ?? 'openai')));
    if ($upProto === 'workbuddy' || $upProto === 'trae') {
        if (isset($upstreamBody['reasoning_effort']) && !is_string($upstreamBody['reasoning_effort'])) {
            unset($upstreamBody['reasoning_effort']);
        }
    } else {
        $upstreamBody = normalize_reasoning_effort($upstreamBody);
    }
    
    // 输出上限保护：三种字段名都是「最大输出 token」的写法，必须一并收敛。
    // 历史实现只截断 max_tokens，而不少客户端（DSH / 新版 OpenAI SDK）发的是
    // max_completion_tokens——它被原样透传，Agnes 等严格上游直接 400：
    //   "max_tokens 不能超过 65536"（实测 request_logs 37723/37725/37727，
    //   客户端发 max_completion_tokens=128000）。新旧字段名由客户端决定，网关不能只认一个。
    foreach (['max_tokens', 'max_completion_tokens', 'max_output_tokens'] as $capField) {
        if (isset($upstreamBody[$capField]) && (int)$upstreamBody[$capField] > 65536) {
            $upstreamBody[$capField] = 65536;
        }
    }
    
    // DeepSeek 优化：密钥级开关
    $upstreamBody = apply_deepseek_optimization($upstreamBody, $model, $keyType, $source);
    
    // 多模态守卫
    if ($hasMultimodal && !source_model_vision_capable($source, $model)) {
        client_api_error('模型 "' . $model . '" 不支持图片/音频/文件等附件输入（纯文本模型），请移除附件，或改用支持视觉的模型（如 mimo-v2.5）', 400, 'unsupported_content_type');
    }
    
    return $upstreamBody;
}

function normalize_reasoning_effort(array $body): array
{
    $effort = $body['reasoning_effort'] ?? null;
    if (!is_string($effort)) {
        return $body;
    }
    
    $effort = strtolower(trim($effort));
    if (!in_array($effort, ['low', 'medium', 'high', 'xhigh', 'none'], true)) {
        $map = [
            'max' => 'xhigh', 'maximum' => 'xhigh', 'absolute' => 'xhigh',
            'min' => 'low', 'minimum' => 'low', 'off' => 'none'
        ];
        if (isset($map[$effort])) {
            $body['reasoning_effort'] = $map[$effort];
        } else {
            unset($body['reasoning_effort']);
        }
    }
    
    return $body;
}

/**
 * DeepSeek 优化：thinking / temperature 注入。
 *
 * 「发不发 thinking」不再是写死规则，而是两级开关（见 common/thinking-mode.php）：
 *   模型级 model_meta.thinking_mode 优先，其次源级 api_sources.thinking_mode，
 *   都=自动时沿用旧规则（密钥 ds_opt=1 且模型名 deepseek 开头才注入）。
 *
 * 为什么必须能关：`thinking` 是 Anthropic 风格字段，AMD 这类严格校验的
 * OpenAI 兼容网关会直接 400 unsupported_parameter（要求改用 reasoning_effort）。
 * 选「从不」时连客户端自己带上的 thinking 也一并摘掉——否则这个上游照样 400。
 * temperature=0.1 仍只跟随「自动」规则，避免给非 deepseek 模型悄悄改采样温度。
 */
function apply_deepseek_optimization(array $body, string $model, ?int $keyType, array $source = []): array
{
    global $client; // 从调用上下文获取

    $dsOpt = (int)($client['ds_opt'] ?? 0);
    $isDeepseekName = str_starts_with(strtolower($model), 'deepseek');

    // 模式解析：模型级优先，其次源级；都未显式设置 → 自动
    $modelMode = thinking_mode_model((int)($source['id'] ?? 0), $model);
    $mode = $modelMode !== THINKING_MODE_AUTO
        ? $modelMode
        : thinking_mode_norm($source['thinking_mode'] ?? THINKING_MODE_AUTO);

    if ($mode === THINKING_MODE_OFF) {
        unset($body['thinking']); // 该上游不接受：我们自己注入的和客户端传入的都摘掉
        return $body;
    }
    if ($mode === THINKING_MODE_ON) {
        if (!isset($body['thinking'])) {
            $body['thinking'] = ['type' => 'enabled'];
        }
        return $body;
    }
    // 自动：旧行为（只在密钥开启优化且模型名 deepseek 开头时注入）
    if ($dsOpt !== 1 || !$isDeepseekName) {
        return $body;
    }
    if (!isset($body['thinking'])) {
        $body['thinking'] = ['type' => 'enabled'];
    }
    if (!isset($body['temperature'])) {
        $body['temperature'] = 0.1;
    }

    return $body;
}
