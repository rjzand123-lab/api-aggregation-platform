<?php
/**
 * Qwen Code 模型目录（protocol=qwen-code 专用）
 *
 * 目录是**固定列表**（报告 3.4）：上游没有 /models 接口给 OAuth 凭据，
 * 官方 CLI 也是把模型写死在 QWEN_OAUTH_MODELS 里，故这里不联网。
 * 能力标注按官方实现与报告：vision-model 支持图片输入，其余按文本编码模型。
 *
 * 关联：common/qwencode-auth.php（凭据结构）、common/qwencode-token.php（续期）、
 *       common/probe-source.php（source_probe_models 分派）
 */
declare(strict_types=1);

require_once __DIR__ . '/qwencode-token.php';

/**
 * 固定模型表。
 * @return array<int,array{id:string,name:string,vision:bool,reasoning:bool,note:string}>
 */
function qwen_catalog_models(): array
{
    return [
        [
            'id'        => 'coder-model',
            'name'      => 'coder-model',
            'vision'    => true,
            'reasoning' => false,
            'note'      => 'Qwen Code 默认编码模型（官方目录里同时标注了视觉能力）',
        ],
        [
            'id'        => 'vision-model',
            'name'      => 'vision-model',
            'vision'    => true,
            'reasoning' => false,
            'note'      => '视觉理解（图片输入）',
        ],
        [
            'id'        => 'qwen3-coder-plus',
            'name'      => 'qwen3-coder-plus',
            'vision'    => false,
            'reasoning' => false,
            'note'      => '通义千问 3 编码增强版',
        ],
        [
            'id'        => 'qwen3-coder-flash',
            'name'      => 'qwen3-coder-flash',
            'vision'    => false,
            'reasoning' => false,
            'note'      => '通义千问 3 编码轻量版（低延迟）',
        ],
    ];
}

/**
 * 「从 API 获取模型」入口（source_probe_models 的 qwen-code 分支）。
 *
 * 目录静态，但仍校验凭据：凭据坏了要立刻在后台报错，而不是等转发时 401。
 *
 * @param array  $source 源记录（取 base_url）
 * @param string $key    源密钥明文（凭据 JSON 或裸 access token）
 * @param int    $keyId  source_keys.id（>0 时续期可回写）
 * @return array{ok:bool,models:array,url:string,error:string,count:int}
 */
function qwen_probe_models(array $source, string $key, int $keyId = 0): array
{
    $base = trim((string)($source['base_url'] ?? ''));
    $url  = $base !== '' ? $base : qwen_default_chat_url();
    $cred = qwen_resolve_credential($key, $keyId);
    if ($cred === null || (string)($cred['accessToken'] ?? '') === '') {
        return [
            'ok'     => false,
            'models' => [],
            'url'    => $url,
            'error'  => '凭据无法解析（缺少 accessToken），请重新做设备码登录',
            'count'  => 0,
        ];
    }
    $models = qwen_catalog_models();
    return [
        'ok'     => true,
        'models' => $models,
        'url'    => $url,
        'error'  => '',
        'count'  => count($models),
    ];
}
