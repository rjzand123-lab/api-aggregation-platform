<?php
/**
 * 反代（Gemini CLI / Google Code Assist）渠道操作路由（管理员）
 *
 *   geminicli_creds_check  用凭据真实跑一次 refresh + loadCodeAssist，验证凭据可用
 *                          （返回 {ok, project, expires_in, error}；失败时附脱敏的上游原文）
 *   geminicli_probe        返回模型目录（静态列表）+ 凭据连通性校验结果
 *
 * 凭据来源与其它反代路由一致：
 *   - credential：内联凭据 JSON（新增源、尚未保存）
 *   - source_id ：已保存的源 → 查库解密（编辑既有源；刷新结果回写该密钥）
 *
 * 安全：POST + 管理员会话 + CSRF；token 只在内存流转，返回体只给前 6 位
 * （token_prefix），上游错误体先脱敏再外传，不写日志。
 *
 * 关联：common/geminicli-auth.php、common/geminicli-project.php、
 *       common/geminicli-catalog.php、api/admin.php
 */
declare(strict_types=1);

require_once __DIR__ . '/../../common/geminicli-token.php';
require_once __DIR__ . '/../../common/geminicli-project.php';
require_once __DIR__ . '/../../common/geminicli-catalog.php';

/**
 * 从请求解析凭据明文与落库目标。
 * @return array{plain:string,keyId:int}
 */
function geminicli_cred_target(array $b): array
{
    $sid = (int)($b['source_id'] ?? 0);
    if ($sid > 0) {
        $st = db()->prepare('SELECT id, key_value FROM source_keys WHERE source_id = ? AND enabled = 1 ORDER BY id ASC LIMIT 1');
        $st->execute([$sid]);
        $row = $st->fetch();
        if (!$row) {
            api_err('该源没有启用的凭据，请先填写并保存', 400);
        }
        return ['plain' => key_decrypt((string)$row['key_value']), 'keyId' => (int)$row['id']];
    }
    $raw = $b['credential'] ?? '';
    if (is_array($raw)) {
        $raw = (string)json_encode($raw, JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE);
    }
    $raw = trim((string)$raw);
    if ($raw === '' || strlen($raw) > 16384) {
        api_err('缺少可用凭据：请粘贴 ~/.gemini/oauth_creds.json 的完整内容', 400);
    }
    return ['plain' => $raw, 'keyId' => 0];
}

// ---------- 凭据验证：真实 refresh + loadCodeAssist ----------
if ($route === 'geminicli_creds_check') {
    api_csrf();
    if ($method !== 'POST') {
        api_err('仅支持 POST', 405);
    }
    $b = api_body();
    $target = geminicli_cred_target($b);
    $useProxy = !empty($b['use_proxy']);
    $cred = geminicli_parse_credential($target['plain']);
    if ($cred === null) {
        api_ok(['ok' => false, 'project' => '', 'expires_in' => 0, 'error' => '凭据不是合法的 oauth_creds.json：需含 access_token 或 refresh_token']);
    }
    $res = geminicli_refresh_token($cred, $useProxy);
    if (!$res['ok'] || $res['credential'] === null) {
        api_ok([
            'ok'            => false,
            'project'       => '',
            'expires_in'    => 0,
            'error'         => (string)$res['error'],
            'upstream_http' => (int)$res['http'],
            'upstream_body' => mb_substr((string)$res['body'], 0, 1200),
        ]);
    }
    $fresh = $res['credential'];
    geminicli_persist_credential($fresh, $target['keyId']);
    $proj = geminicli_load_code_assist($fresh, $useProxy);
    $expiresIn = max(0, (int)(((int)$fresh['expiresAtMs'] - (int)(microtime(true) * 1000)) / 1000));
    if (!$proj['ok']) {
        api_ok([
            'ok'            => false,
            'project'       => '',
            'expires_in'    => $expiresIn,
            'error'         => (string)$proj['error'],
            'token_prefix'  => geminicli_token_prefix((string)$fresh['accessToken']),
            'upstream_http' => (int)$proj['http'],
            'upstream_body' => mb_substr((string)$proj['body'], 0, 1200),
        ]);
    }
    api_ok([
        'ok'           => true,
        'project'      => (string)$proj['project'],
        'expires_in'   => $expiresIn,
        'error'        => '',
        'token_prefix' => geminicli_token_prefix((string)$fresh['accessToken']),
        'has_refresh'  => (string)$fresh['refreshToken'] !== '',
        'message'      => '凭据可用：已成功续期并发现项目号，直接保存即可（首次转发会自动回写项目号）',
    ]);
}

// ---------- 模型目录（测试连接 / 获取模型列表） ----------
if ($route === 'geminicli_probe') {
    api_csrf();
    if ($method !== 'POST') {
        api_err('仅支持 POST', 405);
    }
    $b = api_body();
    $target = geminicli_cred_target($b);
    $src = ['extra_headers' => '', 'use_proxy' => !empty($b['use_proxy']) ? 1 : 0];
    $r = geminicli_probe_models($src, $target['plain'], $target['keyId']);
    if (!$r['ok']) {
        api_err((string)$r['error'], 400);
    }
    api_ok([
        'ok'      => true,
        'count'   => (int)$r['count'],
        'models'  => $r['models'],
        'source'  => 'static',
        'message' => 'Gemini CLI 目录为静态列表（Code Assist 无公开模型接口），已用凭据完成连通性校验',
    ]);
}
