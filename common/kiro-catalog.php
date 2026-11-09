<?php
/**
 * Kiro 模型目录（protocol=kiro 专用）
 *
 * 上游的 /ListAvailableModels 在新运行时端点上不可用（kiro-gateway 注释已确认
 * runtime 端点不提供该接口），因此采用**静态兜底列表**，来源：
 *   jwadow/kiro-gateway → kiro/config.py → FALLBACK_MODELS
 *   （2026-11 版本，含 claude-sonnet-4.5 / claude-haiku-4.5 / deepseek-3.2 /
 *     qwen3-coder-next 等；未在列表中的模型不臆造）
 * 注意：部分模型可能受 Kiro 套餐限制（如免费档无 Opus），调用失败属正常。
 *
 * 「从 API 获取模型」不返回真实目录，但会用凭据做一次 profile 自举，
 * 以便在后台立刻暴露 token 失效，而不是等转发时 403。
 *
 * 关联：common/kiro-upstream.php（模型别名）、common/probe-source.php
 */
declare(strict_types=1);

require_once __DIR__ . '/kiro-token.php';
require_once __DIR__ . '/kiro-profile.php';
require_once __DIR__ . '/kiro-upstream.php';

/**
 * 静态模型表。
 * @return array<int,array{id:string,name:string,note:string}>
 */
function kiro_catalog_models(): array
{
    $ids = [
        'auto'                => 'Kiro 自动选择（上游路由到当前可用模型）',
        'claude-sonnet-4'     => 'Claude Sonnet 4',
        'claude-sonnet-4.5'   => 'Claude Sonnet 4.5（Kiro 主力编码模型）',
        'claude-sonnet-4.6'   => 'Claude Sonnet 4.6',
        'claude-haiku-4.5'    => 'Claude Haiku 4.5（低延迟）',
        'claude-opus-4.5'     => 'Claude Opus 4.5（部分套餐不可用）',
        'claude-opus-4.6'     => 'Claude Opus 4.6（部分套餐不可用）',
        'claude-opus-4.7'     => 'Claude Opus 4.7（部分套餐不可用）',
        'deepseek-3.2'        => 'DeepSeek 3.2',
        'deepseek-v3.2'       => 'DeepSeek 3.2 的别名（发送时映射为 deepseek-3.2）',
        'glm-5'               => 'GLM-5',
        'minimax-m2.1'        => 'MiniMax M2.1',
        'minimax-m2.5'        => 'MiniMax M2.5',
        'qwen3-coder-next'    => 'Qwen3 Coder Next',
        'qwen3-coder'         => 'Qwen3 Coder 的别名（发送时映射为 qwen3-coder-next）',
    ];
    $out = [];
    foreach ($ids as $id => $note) {
        $out[] = ['id' => $id, 'name' => $id, 'note' => $note];
    }
    return $out;
}

/**
 * 「从 API 获取模型」入口（source_probe_models 的 kiro 分支）。
 * 静态目录 + 用 token 拉一次 profileArn 做真实连通性校验。
 *
 * @param array  $source 源记录（取 base_url / use_proxy）
 * @param string $key    源密钥明文（凭据 JSON）
 * @param int    $keyId  source_keys.id（>0 时续期/profile 可回写）
 * @return array{ok:bool,models:array,url:string,error:string,count:int}
 */
function kiro_probe_models(array $source, string $key, int $keyId = 0): array
{
    $useProxy = !empty($source['use_proxy']);
    $url = trim((string)($source['base_url'] ?? ''));
    if ($url === '') {
        $url = 'https://codewhisperer.us-east-1.amazonaws.com/ListAvailableProfiles';
    }
    $cred = kiro_resolve_credential($key, $keyId, $useProxy);
    if ($cred === null || (string)($cred['accessToken'] ?? '') === '') {
        return ['ok' => false, 'models' => [], 'url' => $url, 'error' => '凭据无法解析（缺少 accessToken），请重新做设备码登录', 'count' => 0];
    }
    $cred = kiro_ensure_profile($cred, $keyId, $useProxy);
    if ((string)($cred['profileArn'] ?? '') === '') {
        return ['ok' => false, 'models' => [], 'url' => $url, 'error' => 'token 可能已失效：ListAvailableProfiles 未返回 profileArn，请重新登录', 'count' => 0];
    }
    $models = kiro_catalog_models();
    return ['ok' => true, 'models' => $models, 'url' => $url, 'error' => '', 'count' => count($models)];
}
