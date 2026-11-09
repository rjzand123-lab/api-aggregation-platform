<?php
/**
 * Gemini CLI 模型目录（protocol=gemini-cli 专用）
 *
 * 上游没有可用的模型列表接口（Code Assist 是私有平面），参考实现也是硬编码：
 *   justlovemaki/AIClient2API → src/providers/provider-models.js →
 *   PROVIDER_MODELS['gemini-cli-oauth']（2026-11 版本）
 * 因此这里原样照抄该列表，**不臆造未出现的模型**。
 *
 * 参考实现还会合成 anti- 前缀的「防截断」变体（anti-gemini-3-…），那是它本地的
 * 流式续写特性、不是上游模型，本网关未实现该特性，故不入目录。
 *
 * 目录里的模型全部是 Gemini 3 / 2.5 的多模态文本模型，均可接受图片输入，
 * 因此 vision 标记为 true（与上游能力一致，不是按名字猜测）。
 *
 * 「从 API 获取模型」= 静态列表 + 用凭据真实跑一次续期/项目发现，
 * 以便在后台立刻暴露失效凭据，而不是等转发时 401。
 *
 * 关联：common/geminicli-auth.php、common/geminicli-project.php、common/probe-source.php
 */
declare(strict_types=1);

require_once __DIR__ . '/geminicli-token.php';
require_once __DIR__ . '/geminicli-project.php';

/**
 * 静态模型表（顺序与参考实现一致，首项为缺省模型）。
 * @return array<int,array{id:string,name:string,note:string,vision:bool}>
 */
function geminicli_catalog_models(): array
{
    $rows = [
        'gemini-3-flash-preview'        => 'Gemini 3 Flash 预览版（参考实现的缺省模型）',
        'gemini-2.5-flash'              => 'Gemini 2.5 Flash（稳定，低延迟）',
        'gemini-2.5-flash-lite'         => 'Gemini 2.5 Flash Lite（最省额度）',
        'gemini-2.5-pro'                => 'Gemini 2.5 Pro',
        'gemini-3-pro-preview'          => 'Gemini 3 Pro 预览版',
        'gemini-3.1-pro-preview'        => 'Gemini 3.1 Pro 预览版',
        'gemini-3.1-flash-lite-preview' => 'Gemini 3.1 Flash Lite 预览版',
        'gemini-3.5-flash'              => 'Gemini 3.5 Flash',
        'gemini-3.6-flash'              => 'Gemini 3.6 Flash',
        'gemini-3.7-flash'              => 'Gemini 3.7 Flash',
        'gemini-3.8-flash'              => 'Gemini 3.8 Flash',
    ];
    $out = [];
    foreach ($rows as $id => $note) {
        $out[] = ['id' => $id, 'name' => $id, 'note' => $note, 'vision' => true];
    }
    return $out;
}

/** 缺省模型（模型不在目录内时由上游自行判断，本网关不静默替换） */
function geminicli_default_model(): string
{
    return 'gemini-3-flash-preview';
}

/**
 * 「从 API 获取模型」入口（source_probe_models 的 gemini-cli 分支）。
 * 先续期 + 项目发现（真实连通性校验），再返回静态目录。
 *
 * @param array  $source 源记录（取 use_proxy）
 * @param string $key    源密钥明文（凭据 JSON）
 * @param int    $keyId  source_keys.id（>0 时续期/项目号可回写）
 * @return array{ok:bool,models:array,url:string,error:string,count:int}
 */
function geminicli_probe_models(array $source, string $key, int $keyId = 0): array
{
    $useProxy = !empty($source['use_proxy']);
    $url = GEMINI_CODE_ASSIST . '/' . GEMINI_API_VERSION . ':loadCodeAssist';
    $cred = geminicli_resolve_credential($key, $keyId, $useProxy);
    if ($cred === null) {
        return ['ok' => false, 'models' => [], 'url' => $url, 'error' => '凭据无法解析：请粘贴 ~/.gemini/oauth_creds.json 的完整内容（需含 access_token / refresh_token）', 'count' => 0];
    }
    $proj = geminicli_ensure_project($cred, $keyId, $useProxy);
    if (!$proj['ok']) {
        return ['ok' => false, 'models' => [], 'url' => $url, 'error' => $proj['error'], 'count' => 0];
    }
    $models = geminicli_catalog_models();
    return ['ok' => true, 'models' => $models, 'url' => $url, 'error' => '', 'count' => count($models)];
}
