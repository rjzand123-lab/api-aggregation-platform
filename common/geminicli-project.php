<?php
/**
 * Gemini CLI 项目发现（loadCodeAssist → cloudaicompanionProject）
 *
 * Code Assist 的推理请求必须带 `project`（Google Cloud 项目号），而桌面端
 * oauth_creds.json 里通常没有它——参考实现就是每次初始化时调一次：
 *   POST {CODE_ASSIST}/v1internal:loadCodeAssist
 *   body {"cloudaicompanionProject":"","metadata":{ideType,platform,pluginType,duetProject}}
 * 响应里的 cloudaicompanionProject 即项目号。
 *
 * 缓存策略：先看凭据自带的 project_id（管理员粘贴时可手填，跳过网络），
 * 再看 Redis（按 refresh_token 指纹缓存 1 小时，避免每个请求都探测），
 * 最后才真正调 loadCodeAssist；拿到后写回缓存 + 凭据密文（source_keys）。
 *
 * 关联：common/geminicli-auth.php、common/geminicli-upstream.php、
 *       common/geminicli-catalog.php
 */
declare(strict_types=1);

require_once __DIR__ . '/geminicli-token.php';

/** 项目缓存 TTL（秒）：项目号极少变化，1 小时足够且能兜住上游抖动 */
const GEMINI_PROJECT_TTL = 3600;

/** 缓存键：用 refresh_token 指纹（access_token 每次续期都变，不能做键） */
function geminicli_project_cache_key(array $cred): string
{
    $seed = (string)($cred['refreshToken'] ?? '');
    if ($seed === '') {
        $seed = (string)($cred['accessToken'] ?? '');
    }
    return 'geminicli_project:' . sha1($seed);
}

/** 读缓存（Redis 不可用时返回空串，逻辑继续走网络） */
function geminicli_project_cache_get(array $cred): string
{
    $r = redis();
    if (!$r) {
        return '';
    }
    try {
        $v = $r->get(geminicli_project_cache_key($cred));
        return is_string($v) ? $v : '';
    } catch (\Throwable $e) {
        return '';
    }
}

/** 写缓存（失败静默：缓存不是正确性依赖） */
function geminicli_project_cache_set(array $cred, string $project): void
{
    $r = redis();
    if (!$r || $project === '') {
        return;
    }
    try {
        $r->setex(geminicli_project_cache_key($cred), GEMINI_PROJECT_TTL, $project);
    } catch (\Throwable $e) {
    }
}

/** 从 loadCodeAssist 响应里取项目号（string 或 {id:...} 两种形状都兜） */
function geminicli_project_from_response(array $doc): string
{
    $p = $doc['cloudaicompanionProject'] ?? '';
    if (is_array($p)) {
        return trim((string)($p['id'] ?? ''));
    }
    return trim((string)$p);
}

/** loadCodeAssist 请求体（照抄参考实现的 clientMetadata） */
function geminicli_load_payload(): array
{
    return [
        'cloudaicompanionProject' => '',
        'metadata' => [
            'ideType'     => 'IDE_UNSPECIFIED',
            'platform'    => 'PLATFORM_UNSPECIFIED',
            'pluginType'  => 'GEMINI',
            'duetProject' => '',
        ],
    ];
}

/**
 * 调一次 loadCodeAssist（不缓存、不回写）。
 * @return array{ok:bool,project:string,http:int,error:string,body:string}
 */
function geminicli_load_code_assist(array $cred, bool $useProxy = false): array
{
    $token = trim((string)($cred['accessToken'] ?? ''));
    if ($token === '') {
        return ['ok' => false, 'project' => '', 'http' => 0, 'error' => '凭据缺少 access_token，无法发现项目', 'body' => ''];
    }
    $r = geminicli_http(
        GEMINI_CODE_ASSIST . '/' . GEMINI_API_VERSION . ':loadCodeAssist',
        [
            'Content-Type: application/json',
            'Accept: application/json',
            'Authorization: Bearer ' . $token,
            'X-Goog-Api-Client: ' . GEMINI_API_CLIENT,
        ],
        (string)json_encode(geminicli_load_payload(), JSON_UNESCAPED_SLASHES),
        'POST',
        $useProxy
    );
    if ($r['err'] !== '') {
        return ['ok' => false, 'project' => '', 'http' => 0, 'error' => '网络错误：' . $r['err'], 'body' => ''];
    }
    $j = json_decode($r['body'], true);
    $project = is_array($j) ? geminicli_project_from_response($j) : '';
    $secrets = [(string)($cred['accessToken'] ?? ''), (string)($cred['refreshToken'] ?? '')];
    if ($r['http'] < 200 || $r['http'] >= 300) {
        return [
            'ok'      => false,
            'project' => '',
            'http'    => $r['http'],
            'error'   => 'Google 拒绝 loadCodeAssist（HTTP ' . $r['http'] . '）：' . geminicli_mask($r['body'], $secrets),
            'body'    => geminicli_mask($r['body'], $secrets),
        ];
    }
    if ($project === '') {
        return [
            'ok'      => false,
            'project' => '',
            'http'    => $r['http'],
            'error'   => 'loadCodeAssist 未返回 cloudaicompanionProject：该 Google 账号可能尚未开通 Code Assist（免费档需先在 Gemini CLI 里完成一次登录）',
            'body'    => geminicli_mask($r['body'], $secrets),
        ];
    }
    return ['ok' => true, 'project' => $project, 'http' => $r['http'], 'error' => '', 'body' => ''];
}

/**
 * 解析本次请求要用的项目号：凭据自带 → Redis → loadCodeAssist（并回写）。
 * @return array{ok:bool,project:string,error:string}
 */
function geminicli_ensure_project(array $cred, int $keyId = 0, bool $useProxy = false): array
{
    $own = trim((string)($cred['projectId'] ?? ''));
    if ($own !== '') {
        return ['ok' => true, 'project' => $own, 'error' => ''];
    }
    $cached = geminicli_project_cache_get($cred);
    if ($cached !== '') {
        return ['ok' => true, 'project' => $cached, 'error' => ''];
    }
    $r = geminicli_load_code_assist($cred, $useProxy);
    if (!$r['ok']) {
        return ['ok' => false, 'project' => '', 'error' => $r['error']];
    }
    geminicli_project_cache_set($cred, $r['project']);
    // 项目号随凭据落库：下次请求不必再探测（写失败不影响本次请求）
    $cred['projectId'] = $r['project'];
    geminicli_persist_credential($cred, $keyId);
    return ['ok' => true, 'project' => $r['project'], 'error' => ''];
}
