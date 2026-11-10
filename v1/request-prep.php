<?php
/**
 * 请求预处理：tools 归一化、参数优化、多模态守卫
 */
declare(strict_types=1);

require_once __DIR__ . '/../common/proxy.php';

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
    
    // max_tokens 上限保护
    if (isset($upstreamBody['max_tokens']) && (int)$upstreamBody['max_tokens'] > 65536) {
        $upstreamBody['max_tokens'] = 65536;
    }
    
    // DeepSeek 优化：密钥级开关
    $upstreamBody = apply_deepseek_optimization($upstreamBody, $model, $keyType);
    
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

function apply_deepseek_optimization(array $body, string $model, ?int $keyType): array
{
    global $client; // 从调用上下文获取
    
    $dsOpt = (int)($client['ds_opt'] ?? 0);
    if ($dsOpt !== 1 || !str_starts_with(strtolower($model), 'deepseek')) {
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
