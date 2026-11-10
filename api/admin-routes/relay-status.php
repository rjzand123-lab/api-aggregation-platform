<?php
/**
 * 反代渠道自检路由
 *
 * 把 common/relay.php 登记的协议集中投影成后台可读状态：实现文件是否齐全、已登记
 * 渠道数、模型目录交集、最后一次 HEAD 探测结果（settings 缓存 300 秒）。
 * 探测只对 default_url 的 host 发一次 HEAD（3 秒、不跟随重定向），单次请求最多探一个
 * 渠道，避免后台「探测全部」打满 PHP-FPM。出境可达性以 Gemini CLI 为代表。
 *
 * 关联：common/relay.php、api/admin.php、admin/relay.html + static/js/admin-relay*.js。
 */
declare(strict_types=1);

require_once __DIR__ . '/../../common/relay.php';

/** 协议 id => 实现文件前缀（qwen-code/gemini-cli 与 id 不同，不可按 id 拼） */
const RELAY_FILE_PREFIX = [
    'workbuddy'  => 'workbuddy',
    'qoder'      => 'qoder',
    'qwen-code'  => 'qwencode',
    'iflow'      => 'iflow',
    'kiro'       => 'kiro',
    'gemini-cli' => 'geminicli',
    'trae'       => 'trae',
];
/** 协议 id => 认证方式（前端映射中文，不把展示文案写进模板） */
const RELAY_AUTH_KIND = [
    'workbuddy'  => 'qr',
    'qoder'      => 'pat',
    'qwen-code'  => 'device_code',
    'iflow'      => 'api_key',
    'kiro'       => 'device_code',
    'gemini-cli' => 'creds_json',
    'trae'       => 'upload_file',
];
/** 协议 id => 应存在的实现文件后缀（present 用 glob 实测，missing 由差集给出） */
const RELAY_EXPECTED_FILES = [
    'workbuddy'  => ['auth', 'refresh', 'catalog', 'upstream', 'login', 'billing', 'probe-effort'],
    'qoder'      => ['auth', 'token', 'catalog', 'upstream', 'sign', 'stream'],
    'qwen-code'  => ['auth', 'token', 'catalog', 'upstream', 'device'],
    'iflow'      => ['auth', 'catalog', 'upstream'],
    'kiro'       => ['auth', 'token', 'catalog', 'upstream', 'device', 'eventstream', 'messages', 'profile', 'stream'],
    'gemini-cli' => ['auth', 'token', 'catalog', 'upstream', 'messages', 'project', 'response', 'stream', 'tools'],
    'trae'       => ['auth', 'upstream', 'stream', 'stream-util', 'aggregate', 'catalog', 'rate', 'account', 'models', 'vscdb', 'vault', 'vault-const', 'vault-parse'],
];
/** 境外端点代表协议；后续 codex/grok 登记后自动纳入 */
const RELAY_OVERSEAS_PROTOCOLS = ['gemini-cli', 'codex', 'grok'];
/** 实现文件统计：glob 实测 present，差集得到 missing，total = present + missing */
function relay_impl_files(string $id): array
{
    $prefix = RELAY_FILE_PREFIX[$id] ?? $id;
    $found = glob(dirname(__DIR__, 2) . '/common/' . $prefix . '-*.php') ?: [];
    $present = count($found);
    $have = [];
    foreach ($found as $path) {
        $have[] = substr(basename($path), strlen($prefix) + 1, -4); // 去掉 "前缀-" 与 ".php"
    }
    $missing = [];
    foreach (RELAY_EXPECTED_FILES[$id] ?? [] as $suffix) {
        if (!in_array($suffix, $have, true)) {
            $missing[] = $prefix . '-' . $suffix . '.php';
        }
    }
    return ['total' => $present + count($missing), 'present' => $present, 'missing' => $missing];
}
require_once __DIR__ . '/../../common/relay-probe.php';

/** 组装每家协议的状态行（顺序与 relay_protocols() 一致） */
function relay_status_items(): array
{
    $stats = [];
    foreach (db()->query('SELECT protocol, COUNT(*) AS total, SUM(status = 1) AS enabled FROM api_sources GROUP BY protocol')->fetchAll() as $row) {
        $stats[(string)$row['protocol']] = ['total' => (int)$row['total'], 'enabled' => (int)$row['enabled']];
    }
    $catalog = db_has_table('model_catalog')
        ? db()->query('SELECT model_name FROM model_catalog')->fetchAll(PDO::FETCH_COLUMN)
        : null;
    $items = [];
    foreach (relay_protocols() as $id => $meta) {
        $models = [];
        $stmt = db()->prepare('SELECT models FROM api_sources WHERE protocol = ?');
        $stmt->execute([$id]);
        foreach ($stmt->fetchAll(PDO::FETCH_COLUMN) as $raw) {
            $list = json_decode((string)$raw, true);
            if (!is_array($list)) {
                continue;
            }
            foreach ($list as $m) {
                if (is_string($m) && $m !== '') {
                    $models[$m] = true;
                }
            }
        }
        $modelNames = array_keys($models);
        if ($catalog !== null) {
            $modelNames = array_intersect($modelNames, $catalog);
        }
        $items[] = [
            'id'          => (string)$id,
            'name'        => (string)$meta['name'],
            'note'        => (string)$meta['note'],
            'credential'  => (string)$meta['credential'],
            'default_url' => (string)$meta['default_url'],
            'auth_kind'   => RELAY_AUTH_KIND[$id] ?? 'unknown',
            'impl_files'  => relay_impl_files((string)$id),
            'sources'     => $stats[$id] ?? ['total' => 0, 'enabled' => 0],
            'models'      => count(array_unique($modelNames)),
            'probe'       => relay_probe_cache((string)$id),
        ];
    }
    return $items;
}
/** 出境可达性：以境外端点代表协议的缓存探测结果为准，checked_at 取最近一次 */
function relay_network_state(): array
{
    $known = relay_protocols();
    $overseas = false;
    $checked = 0;
    foreach (RELAY_OVERSEAS_PROTOCOLS as $id) {
        if (!isset($known[$id])) {
            continue;
        }
        $probe = relay_probe_cache((string)$id);
        $checked = max($checked, $probe['checked_at']);
        if ($probe['state'] === 'ok') {
            $overseas = true;
        }
    }
    return ['overseas' => $overseas, 'checked_at' => $checked];
}
if ($route === 'relay_status') {
    api_ok(['items' => relay_status_items(), 'network' => relay_network_state()]);
}
if ($route === 'relay_probe') {
    if ($method !== 'POST') {
        api_err('仅支持 POST', 405);
    }
    api_csrf();
    $b = api_body();
    $id = is_string($b['id'] ?? null) ? (string)$b['id'] : '';
    $protocols = relay_protocols();
    if (!isset($protocols[$id])) {
        api_err('未知渠道');
    }
    $r = relay_probe_host((string)$protocols[$id]['default_url']);
    $cache = ['state' => $r['state'], 'http' => $r['http'], 'ms' => $r['ms'], 'checked_at' => time()];
    setting_put('relay_probe_' . $id, json_encode($cache, JSON_UNESCAPED_UNICODE));
    api_ok(['id' => $id] + $cache);
}

api_err('未知接口', 404);
