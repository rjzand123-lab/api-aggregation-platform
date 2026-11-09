<?php
/**
 * Qoder 模型目录拉取与归一（protocol=qoder 专用）
 *
 * 职责单一：GET /algo/api/v2/model/list?Encode=1（COSY 签名，响应是明文 JSON），
 * 把 chat[] 归一成后台/探测可用的 [{id,name,vision,multiplier,...}]。
 *
 * 关联文件：
 *   - common/qoder-auth.php   凭据解析与续期（qoder_resolve_credential）
 *   - common/qoder-sign.php   COSY 头 / qoder_headers_list
 *   - api/admin-routes/qoder.php  qoder_probe 路由
 */
declare(strict_types=1);

require_once __DIR__ . '/qoder-token.php';

/** 宽松取数字：数字或数字串都认 */
function qoder_num(mixed $v): ?float
{
    if (is_int($v) || is_float($v)) {
        return (float)$v;
    }
    if (is_string($v) && is_numeric(trim($v))) {
        return (float)trim($v);
    }
    return null;
}

/** 宽松取布尔：bool / 1 / "1" 认，其余 null（不猜） */
function qoder_bool(mixed $v): ?bool
{
    if (is_bool($v)) {
        return $v;
    }
    if ($v === 1 || $v === '1') {
        return true;
    }
    if ($v === 0 || $v === '0') {
        return false;
    }
    return null;
}

/** 上下文窗口：优先 context_config 里最大的 token_count，其次 max_input_tokens */
function qoder_context_window(array $m): int
{
    $best = 0;
    $cfg = $m['context_config'] ?? null;
    if (is_array($cfg)) {
        foreach ($cfg as $w) {
            $n = is_array($w) ? qoder_num($w['token_count'] ?? null) : null;
            if ($n !== null && $n > $best) {
                $best = (int)$n;
            }
        }
    }
    if ($best > 0) {
        return $best;
    }
    return (int)(qoder_num($m['max_input_tokens'] ?? null) ?? 0);
}

/**
 * 归一 chat[] 条目。倍率取 price_factor（界面按 n× 显示），
 * 视觉只信 is_vl，思考只信 is_reasoning —— 不按模型名猜。
 *
 * @return array<int,array{id:string,name:string,vision:bool,multiplier:?float,reasoning:bool,context_window:int,max_tokens:int}>
 */
function qoder_normalize_models(array $chat): array
{
    $out = [];
    foreach ($chat as $m) {
        if (!is_array($m)) {
            continue;
        }
        $enabled = qoder_bool($m['enable'] ?? null);
        if ($enabled === false) {
            continue;
        }
        $id = trim((string)($m['key'] ?? $m['model_key'] ?? ''));
        if ($id === '') {
            continue;
        }
        $out[] = [
            'id'             => $id,
            'name'           => (string)($m['display_name'] ?? $m['name'] ?? $id) ?: $id,
            'vision'         => qoder_bool($m['is_vl'] ?? null) === true,
            'multiplier'     => qoder_num($m['price_factor'] ?? null),
            'reasoning'      => qoder_bool($m['is_reasoning'] ?? null) === true,
            'context_window' => qoder_context_window($m),
            'max_tokens'     => (int)(qoder_num($m['max_output_tokens'] ?? null) ?? 0),
        ];
    }
    return $out;
}

/**
 * 从 Qoder 拉一次模型目录。
 *
 * @param array  $source 源记录（取 extra_headers / use_proxy）
 * @param string $key    源密钥明文（凭据 JSON 或裸 token）
 * @param int    $keyId  source_keys.id（>0 时续期可回写）
 * @return array{ok:bool,models:array,url:string,error:string,count:int}
 */
function qoder_probe_models(array $source, string $key, int $keyId = 0): array
{
    $url = QODER_GATEWAY . QODER_MODEL_PATH;
    $cred = qoder_resolve_credential($key, $keyId);
    if ($cred === null || (string)$cred['token'] === '' || (string)$cred['uid'] === '') {
        return ['ok' => false, 'models' => [], 'url' => $url, 'error' => '凭据无法解析（缺少 token 或 uid），请重新登录 Qoder', 'count' => 0];
    }
    try {
        $headers = qoder_headers_list(qoder_cosy_headers(null, $url, $cred));
    } catch (\Throwable $e) {
        return ['ok' => false, 'models' => [], 'url' => $url, 'error' => '生成 Qoder 签名失败，请检查服务器 OpenSSL 扩展', 'count' => 0];
    }
    $headers[] = 'Accept: application/json';
    $headers[] = 'User-Agent: qoder-connect';
    // 附加头与代理：不调用 proxy-upstream.php 的 merge_extra_headers（会形成循环依赖），内联同等过滤
    $extra = json_decode((string)($source['extra_headers'] ?? ''), true);
    if (is_array($extra)) {
        foreach ($extra as $k => $v) {
            $k = (string)$k;
            $v = (string)$v;
            if ($k === '' || strpbrk($k, "\r\n") !== false || strpbrk($v, "\r\n") !== false) {
                continue;
            }
            $headers[] = $k . ': ' . $v;
        }
    }
    $ch = curl_init($url);
    $opt = [
        CURLOPT_RETURNTRANSFER => true,
        CURLOPT_CONNECTTIMEOUT => 6,
        CURLOPT_TIMEOUT        => 30,
        CURLOPT_FOLLOWLOCATION => false,
        CURLOPT_HTTPHEADER     => $headers,
    ];
    if (!empty($source['use_proxy']) && function_exists('curl_apply_proxy')) {
        curl_apply_proxy($ch, $source);
    }
    curl_setopt_array($ch, $opt);
    $raw = curl_exec($ch);
    $http = (int)curl_getinfo($ch, CURLINFO_RESPONSE_CODE);
    $err = curl_error($ch);
    if ($err !== '') {
        return ['ok' => false, 'models' => [], 'url' => $url, 'error' => '请求失败：' . $err, 'count' => 0];
    }
    if ($http < 200 || $http >= 300) {
        $brief = trim((string)preg_replace('/\s+/', ' ', substr(is_string($raw) ? $raw : '', 0, 160)));
        return ['ok' => false, 'models' => [], 'url' => $url, 'error' => 'HTTP ' . $http . '：无法获取模型目录' . ($brief !== '' ? '（' . $brief . '）' : ''), 'count' => 0];
    }
    $j = json_decode(is_string($raw) ? $raw : '', true);
    $chat = is_array($j) && is_array($j['chat'] ?? null) ? $j['chat'] : null;
    if ($chat === null) {
        return ['ok' => false, 'models' => [], 'url' => $url, 'error' => '响应不是 Qoder 模型目录（无 chat 数组）', 'count' => 0];
    }
    $models = qoder_normalize_models($chat);
    if (count($models) === 0) {
        return ['ok' => false, 'models' => [], 'url' => $url, 'error' => '目录里没有可用模型（可能凭据失效或客户端版本过旧）', 'count' => 0];
    }
    return ['ok' => true, 'models' => $models, 'url' => $url, 'error' => '', 'count' => count($models)];
}
