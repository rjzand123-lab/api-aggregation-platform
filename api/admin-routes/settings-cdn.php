<?php
/**
 * 后台系统设置 /「CDN 真实 IP」路由（settings-cdn.php）
 * 职责：读写 settings 表中的 cdn_mode / cdn_trusted_cidrs / cdn_ip_header / cdn_trust_all，
 *       并返回按当前配置解析出的客户端 IP（common/client-ip.php 的 client_ip_resolve）。
 * 挂载：api/admin-routes/settings.php 按 $route 引入；管理员会话与 CSRF 沿用 api/admin.php 分发机制。
 * GET  cdn_settings → { cdn_mode, cdn_trusted_cidrs, cdn_ip_header, cdn_trust_all, detected_ip }
 * POST cdn_set      → { saved, message }（入参 mode / trusted_cidrs / ip_header / trust_all）
 */
declare(strict_types=1);

require_once __DIR__ . '/../../common/client-ip.php';

/** 合法模式与透传头白名单（与 common/client-ip.php 的解析逻辑保持一致） */
function cdn_allowed_modes(): array { return ['off', 'cloudflare', 'proxy']; }
function cdn_allowed_headers(): array { return ['x-forwarded-for', 'x-real-ip', 'cf-connecting-ip']; }

/**
 * 校验单项「IP 或 CIDR」。
 * 严格要求：不带端口/空格；CIDR 只允许一个 "/"，前缀为纯十进制且在 32/128 位上限内。
 */
function cdn_valid_ip_or_cidr(string $item): bool
{
    $item = trim($item);
    if ($item === '') { return false; }
    if (strpos($item, '/') === false) {
        return filter_var($item, FILTER_VALIDATE_IP) !== false;
    }
    if (substr_count($item, '/') !== 1) { return false; }
    [$net, $bits] = explode('/', $item, 2);
    $net = trim($net);
    $bits = trim($bits);
    if (filter_var($net, FILTER_VALIDATE_IP) === false) { return false; }
    if ($bits === '' || strlen($bits) > 3 || !ctype_digit($bits)) { return false; }
    if ((string)(int)$bits !== $bits) { return false; }   // 拒绝 01 这类前导零写法
    $max = strpos($net, ':') !== false ? 128 : 32;         // IPv6 无冒号必为 IPv4
    return (int)$bits <= $max;
}

/**
 * 拆分并逐项校验逗号分隔的网段。
 * @return array{0:string,1:string} [规范化后的字符串(逗号+空格连接), 错误信息(空=通过)]
 */
function cdn_normalize_cidrs(string $raw): array
{
    $raw = trim($raw);
    if ($raw === '') { return ['', '']; }                 // 允许留空（cloudflare 模式回退内置网段）
    if (strlen($raw) > 2000) { return ['', '可信网段长度不能超过 2000 字符']; }
    $out = [];
    foreach (explode(',', $raw) as $i => $item) {
        $item = trim($item);
        if ($item === '') { continue; }                    // 容忍末尾/连续逗号
        if (!cdn_valid_ip_or_cidr($item)) {
            $shown = mb_substr($item, 0, 60);
            return ['', '可信网段第 ' . ($i + 1) . ' 项不是合法 IP 或 CIDR：' . $shown];
        }
        $out[] = $item;
    }
    return [implode(', ', $out), ''];
}

// ---------- 读取当前配置 + 当前识别到的客户端 IP ----------
if ($route === 'cdn_settings') {
    $mode = strtolower(trim(setting_get('cdn_mode', 'off')));
    if (!in_array($mode, cdn_allowed_modes(), true)) { $mode = 'off'; }   // 脏数据兜底
    $header = strtolower(trim(setting_get('cdn_ip_header', 'x-forwarded-for')));
    if (!in_array($header, cdn_allowed_headers(), true)) { $header = 'x-forwarded-for'; }
    api_ok([
        'cdn_mode'          => $mode,
        'cdn_trusted_cidrs' => setting_get('cdn_trusted_cidrs', ''),
        'cdn_ip_header'     => $header,
        'cdn_trust_all'     => setting_get('cdn_trust_all', '0') === '1' ? 1 : 0,
        'detected_ip'       => client_ip_resolve(),
    ]);
}

// ---------- 保存配置（CSRF + POST） ----------
if ($route === 'cdn_set') {
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $b = api_body();

    // 标量守卫：数组/对象/bool 直接拒绝，避免 (string) 强转触发 Array to string 告警
    $modeRaw = $b['mode'] ?? '';
    if (!is_string($modeRaw)) { api_err('模式无效：只能是 off / cloudflare / proxy'); }
    $mode = strtolower(trim($modeRaw));
    if (!in_array($mode, cdn_allowed_modes(), true)) { api_err('模式无效：只能是 off / cloudflare / proxy'); }

    $headerRaw = $b['ip_header'] ?? '';
    if (!is_string($headerRaw)) { api_err('透传头无效：只能是 x-forwarded-for / x-real-ip / cf-connecting-ip'); }
    $header = strtolower(trim($headerRaw));
    if (!in_array($header, cdn_allowed_headers(), true)) {
        api_err('透传头无效：只能是 x-forwarded-for / x-real-ip / cf-connecting-ip');
    }

    $trust = $b['trust_all'] ?? null;
    if (!in_array($trust, [0, 1, '0', '1'], true)) { api_err('信任任意来源只能是 0 或 1'); }

    $rawCidrs = $b['trusted_cidrs'] ?? '';
    if (!is_string($rawCidrs)) { api_err('可信网段必须是字符串'); }
    [$cidrs, $err] = cdn_normalize_cidrs($rawCidrs);
    if ($err !== '') { api_err($err); }

    setting_put('cdn_mode', $mode);
    setting_put('cdn_trusted_cidrs', $cidrs);
    setting_put('cdn_ip_header', $header);
    setting_put('cdn_trust_all', (string)(int)$trust);
    api_ok(['saved' => 1, 'message' => '已保存']);
}
