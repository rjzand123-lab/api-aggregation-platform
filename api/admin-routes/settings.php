<?php
/**
 * 后台系统设置路由：注册开关（settings 表）+ 最近注册审计 + 会话空闲超时
 * 另含：营销激励、模型命名模式、调试开关、路由与模型 ID 运行时开关。
 * 仅管理员会话可访问（api/admin.php 在分发前已 api_require_admin）。
 */
declare(strict_types=1);

require_once __DIR__ . '/../../common/register.php';

if ($route === 'register_status') {
    $recent = [];
    if (db_has_table('user_registrations')) {
        $recent = db()->query(
            'SELECT username, ip, created_at FROM user_registrations ORDER BY id DESC LIMIT 20'
        )->fetchAll();
    }
    api_ok(['enabled' => register_enabled() ? 1 : 0, 'recent' => $recent]);
}

if ($route === 'register_set') {
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $on = (int)(api_body()['enabled'] ?? 0) === 1 ? 1 : 0;
    setting_put('register_enabled', (string)$on);
    api_ok(['enabled' => $on]);
}

if ($route === 'session_settings') {
    api_ok(['idle_timeout' => session_idle_timeout()]);
}

if ($route === 'session_set') {
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $minutes = (int)(api_body()['idle_timeout'] ?? 0);
    if ($minutes < 0 || $minutes > 10080) { api_err('超时分钟数须为 0-10080（0=不限制）'); }
    setting_put('session_idle_timeout', (string)$minutes);
    api_ok(['idle_timeout' => $minutes]);
}

// ---------- 营销激励：注册赠额 + 每日签到 ----------
if ($route === 'marketing_settings') {
    api_ok([
        'signup_bonus'   => (float)setting_get('signup_bonus', '0'),
        'checkin_enabled'=> setting_get('checkin_enabled', '0') === '1' ? 1 : 0,
        'checkin_min'    => (float)setting_get('checkin_min', '0'),
        'checkin_max'    => (float)setting_get('checkin_max', '0'),
    ]);
}

if ($route === 'marketing_set') {
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $b = api_body();
    $signup = round((float)($b['signup_bonus'] ?? 0), 2);
    if ($signup < 0 || $signup > 1000) { api_err('注册赠额须为 0-1000 元（0=不送）'); }
    $enabled = (int)($b['checkin_enabled'] ?? 0) === 1 ? 1 : 0;
    $min = round((float)($b['checkin_min'] ?? 0), 2);
    $max = round((float)($b['checkin_max'] ?? 0), 2);
    if ($min < 0 || $max < 0 || $min > 100 || $max > 100) { api_err('签到金额须为 0-100 元'); }
    if ($enabled && ($min <= 0 || $max <= 0)) { api_err('开启签到须填写大于 0 的金额区间'); }
    if ($enabled && $min > $max) { api_err('签到金额下限不能大于上限'); }
    setting_put('signup_bonus', (string)$signup);
    setting_put('checkin_enabled', (string)$enabled);
    setting_put('checkin_min', (string)$min);
    setting_put('checkin_max', (string)$max);
    api_ok(['saved' => 1]);
}

// ---------- 模型命名模式（settings.naming_mode，全局决定 /v1/models 模型 ID 样式） ----------
if ($route === 'naming_settings') {
    require_once __DIR__ . '/../../common/model-tiers.php';
    $modePrefix = [
        'english'  => ['free', 'mid', 'high', 'paid'],
        'english2' => ['free', 'standard', 'premium', 'paid'],
        'chinese'  => ['免费', '中等', '高级', '付费'],
        'family'   => null,
    ];
    $examples = [];
    $seen = [];
    foreach (db()->query("SELECT tier, models FROM api_sources WHERE status = 1 ORDER BY priority ASC, id ASC") as $src) {
        foreach ((array)json_decode((string)$src['models'], true) as $m) {
            if ((string)$m === '*' || isset($seen[$m])) { continue; }
            $seen[$m] = true;
            $tier = (int)$src['tier'];
            $ids = [];
            foreach ($modePrefix as $mode => $prefixes) {
                $ids[$mode] = $prefixes === null
                    ? family_prefix_for_model((string)$m) . '/' . $m
                    : $prefixes[$tier] . '/' . $m;
            }
            $examples[] = ['model' => (string)$m, 'tier' => $tier, 'ids' => $ids];
            if (count($examples) >= 4) { break 2; }
        }
    }
    api_ok([
        'mode'     => naming_mode(),
        'modes'    => [
            'english'  => ['label' => '档位英文（默认）', 'note' => '调用必须以档位前缀开头（free/mid/high/paid）'],
            'english2' => ['label' => '英文直白', 'note' => '调用必须以档位前缀开头（free/standard/premium/paid）'],
            'chinese'  => ['label' => '中文档位', 'note' => '调用必须以档位前缀开头（免费/中等/高级/付费）'],
            'family'   => ['label' => '模型族', 'note' => '族名按模型自动生成；档位由密钥类型决定，同名跨档报错'],
        ],
        'examples' => $examples,
    ]);
}

if ($route === 'naming_set') {
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $m = (string)(api_body()['mode'] ?? '');
    if (!in_array($m, ['english', 'english2', 'chinese', 'family'], true)) { api_err('命名模式无效'); }
    setting_put('naming_mode', $m);
    api_ok(['mode' => $m]);
}

// ---------- 请求载荷记录开关（settings.payload_log，默认关闭） ----------
// 开启后网关才会把每次请求的请求体/上游错误体压缩落盘（runtime/logs/payload/），
// 后台日志页的「查看请求」按钮才有内容；关闭则完全不记录（省磁盘与压缩开销）。
if ($route === 'payload_settings') {
    require_once __DIR__ . '/../../common/payload-store.php';
    $files = 0;
    $bytes = 0;
    try {
        $it = new RecursiveIteratorIterator(
            new RecursiveDirectoryIterator(payload_root(), FilesystemIterator::SKIP_DOTS),
            RecursiveIteratorIterator::LEAVES_ONLY
        );
        foreach ($it as $f) {
            if ($f->isFile()) { $files++; $bytes += (int)$f->getSize(); }
        }
    } catch (\Throwable $e) {
        // 目录不存在/不可读时只少个占用统计，不影响开关读写
    }
    api_ok(['enabled' => payload_log_enabled() ? 1 : 0, 'files' => $files, 'bytes' => $bytes]);
}

if ($route === 'payload_set') {
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $on = (int)(api_body()['enabled'] ?? 0) === 1 ? 1 : 0;
    require_once __DIR__ . '/../../common/payload-store.php';
    setting_put(payload_log_key(), (string)$on);
    api_ok(['enabled' => $on]);
}

// ---------- 调试模式（统一调试开关，见 common/debug.php） ----------
if ($route === 'debug_status') {
    $logBytes = is_file(DEBUG_LOG_FILE) ? (int)@filesize(DEBUG_LOG_FILE) : 0;
    api_ok([
        'enabled'        => debug_enabled() ? 1 : 0,
        'config_default' => debug_config_default() ? 1 : 0,
        'flag_file'      => is_file(DEBUG_FLAG_FILE) ? 1 : 0,
        'log_bytes'      => $logBytes,
    ]);
}

if ($route === 'debug_set') {
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $on = (int)(api_body()['enabled'] ?? 0) === 1;
    // 只写/删 runtime 标记文件：config.php 为 root:root，www 不可写，且不应为开关放开该权限
    if ($on) {
        if (@file_put_contents(DEBUG_FLAG_FILE, date('c') . PHP_EOL) === false) {
            api_err('无法写入 runtime/debug.on，请检查 runtime 目录权限');
        }
        @chmod(DEBUG_FLAG_FILE, 0644);
    } else {
        @unlink(DEBUG_FLAG_FILE);
    }
    api_ok(['enabled' => debug_enabled() ? 1 : 0]);
}

if ($route === 'debug_clear_log') {
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    @unlink(DEBUG_LOG_FILE);
    api_ok(['log_bytes' => 0]);
}

// ---------- 路由与模型 ID（运行时开关，直接决定线上选源与 /v1/models 输出） ----------
// route_use_abilities：1=选源走 abilities 物化索引（更快），0=逐源扫描（旧逻辑，默认）
// expose_bare_model_ids：1=额外兼容裸模型名调用（默认，旧客户端），0=只接受命名模式前缀 ID；列表始终按命名模式输出
if ($route === 'routing_settings') {
    api_ok([
        'use_abilities' => setting_get('route_use_abilities', '0') === '1' ? 1 : 0,
        // 兼容裸名：默认开（旧客户端仍可裸名调用）；列表输出不受它影响
        'expose_bare'   => setting_get('expose_bare_model_ids', '1') === '0' ? 0 : 1,
    ]);
}

if ($route === 'routing_set') {
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $b = api_body();
    // 两个字段都可选：只更新显式传入的项；只接受 0/1（含字符串形式），其余一律拒绝
    $map = ['use_abilities' => 'route_use_abilities', 'expose_bare' => 'expose_bare_model_ids'];
    foreach ($map as $field => $key) {
        if (!array_key_exists($field, $b)) { continue; }
        if (!in_array($b[$field], [0, 1, '0', '1'], true)) { api_err('参数不合法'); }
        setting_put($key, (string)(int)$b[$field]);
    }
    api_ok(['message' => '已保存']);
}

// ---------- CDN 真实 IP（读/存 + 当前识别 IP；实现在 settings-cdn.php，避免本文件继续膨胀） ----------
if (in_array($route, ['cdn_settings', 'cdn_set'], true)) {
    require __DIR__ . '/settings-cdn.php';
}
