<?php
/**
 * 上游模型列表获取与能力解析
 * 被 common/probe.php require。
 */
declare(strict_types=1);

function _probe_read_cache(int $sid): ?array
{
    $r = redis();
    if ($r) {
        try {
            $cached = $r->get('caps:' . $sid);
            if ($cached !== false) {
                $data = json_decode($cached, true);
                if (is_array($data)) {
                    return $data;
                }
            }
        } catch (\Throwable $e) {}
    }
    
    $cacheFile = sys_get_temp_dir() . '/aiapi_caps_' . $sid . '.json';
    if (is_file($cacheFile)) {
        $mtime = @filemtime($cacheFile);
        if ($mtime !== false && (time() - $mtime) < 300) {
            $raw = @file_get_contents($cacheFile);
            $data = $raw !== false ? json_decode($raw, true) : null;
            if (is_array($data)) {
                return $data;
            }
        }
    }
    
    return null;
}

function _probe_get_key(array $source, int $sid): string
{
    $keys = source_keys_enabled($sid);
    if ($keys) {
        return key_decrypt((string)$keys[0]['key_value']);
    }
    if (db_has_column('api_sources', 'api_key')) {
        return key_decrypt((string)($source['api_key'] ?? ''));
    }
    return '';
}

function _probe_build_headers(array $source): array
{
    $extraHeaders = [];
    $extra = json_decode((string)($source['extra_headers'] ?? ''), true);
    if (is_array($extra)) {
        foreach ($extra as $h => $v) {
            if (is_string($h) && $h !== '' && !in_array($h, ['Authorization'], true)) {
                $extraHeaders[] = $h . ': ' . (string)$v;
            }
        }
    }
    return $extraHeaders;
}

function _probe_write_cache(int $sid, array $caps): void
{
    $cacheFile = sys_get_temp_dir() . '/aiapi_caps_' . $sid . '.json';
    @file_put_contents($cacheFile, json_encode($caps, JSON_UNESCAPED_UNICODE));
    
    $r = redis();
    if ($r) {
        try { $r->setex('caps:' . $sid, 300, json_encode($caps, JSON_UNESCAPED_UNICODE)); } catch (\Throwable $e) {}
    }
}

/**
 * 从上游获取模型能力清单（GET {base}/models）。
 * @return array<string, array{reasoning:bool,tools:bool,json_mode:bool,vision:bool}> 模型id => 能力
 */
function source_model_capabilities(array $source): array
{
    static $mem = [];
    $sid = (int)($source['id'] ?? 0);
    if ($sid <= 0) return [];
    if (array_key_exists($sid, $mem)) return $mem[$sid];

    $cached = _probe_read_cache($sid);
    if ($cached !== null) {
        $mem[$sid] = $cached;
        return $cached;
    }

    $key = _probe_get_key($source, $sid);
    if ($key === '') {
        $mem[$sid] = [];
        return [];
    }

    $extraHeaders = _probe_build_headers($source);
    $res = api_fetch_models_raw((string)$source['base_url'], $key, $extraHeaders, !empty($source['use_proxy']));
    
    $caps = [];
    if ($res['ok']) {
        foreach ($res['models'] as $m) {
            $caps[$m['id']] = $m['caps'];
        }
    }
    
    _probe_write_cache($sid, $caps);
    $mem[$sid] = $caps;
    return $caps;
}

/**
 * 拉取上游模型原始列表并解析能力（supported_features + input_modalities）。
 * @return array ['ok'=>bool, 'models'=>[['id'=>string,'caps'=>array],..], 'error'=>string]
 */
function api_fetch_models_raw(string $baseUrl, string $apiKey, array $extraHeaders = [], bool $useProxy = false): array
{
    $url = rtrim($baseUrl, '/');
    $mUrl = (string)preg_replace('#/(chat/completions|responses)$#', '/models', $url);
    if ($mUrl === $url && strpos($url, '/models') === false) {
        $mUrl = $url . '/models';
    }
    $r = api_probe_request('GET', $mUrl, $apiKey, null, $extraHeaders, $useProxy);
    if ($r['err'] !== '') {
        return ['ok' => false, 'models' => [], 'error' => '请求失败：' . $r['err']];
    }
    if ($r['http'] < 200 || $r['http'] >= 300) {
        if ($r['http'] >= 300 && $r['http'] < 400) {
            return ['ok' => false, 'models' => [], 'error' => api_probe_redirect_error((int)$r['http'], (string)($r['location'] ?? ''))];
        }
        return ['ok' => false, 'models' => [], 'error' => '上游 HTTP ' . $r['http']];
    }
    $j = json_decode($r['body'], true);
    $list = is_array($j) ? ($j['data'] ?? null) : null;
    if (!is_array($list)) {
        return ['ok' => false, 'models' => [], 'error' => '响应无 data 数组'];
    }
    $out = [];
    foreach ($list as $m) {
        if (!is_array($m)) continue;
        $id = (string)($m['id'] ?? '');
        if ($id === '') continue;
        $feats = is_array($m['supported_features'] ?? null) ? $m['supported_features'] : [];
        $mods  = is_array($m['input_modalities'] ?? null) ? $m['input_modalities'] : [];
        $out[] = [
            'id'   => $id,
            'caps' => [
                'reasoning' => in_array('reasoning', $feats, true),
                'tools'     => in_array('tools', $feats, true),
                'json_mode' => in_array('json_mode', $feats, true),
                'vision'    => in_array('image', $mods, true),
            ],
        ];
    }
    return ['ok' => true, 'models' => $out, 'error' => ''];
}
