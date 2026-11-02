<?php
/**
 * 公共引导：所有非安装页面必须先引入本文件
 * 职责：加载配置、设置时区、检查安装锁、按需连接数据库
 */
declare(strict_types=1);

// ---------- 传输层加固：公网域名 HTTP 明文一律 301 → HTTPS ----------
// 登录 cookie 仅在 HTTPS 下带 Secure 标志；公网 http 直连会让凭据与会话走明文。
// 内网 host（局域网 IP / 127.0.0.15 / 本机测试端口）保留 http 访问（自用站点特性）。
// 站点公网 DNS 走 Cloudflare 代理（Flexible 回源），源站实际收到的是明文 http；
// 此时 X-Forwarded-Proto: https 表示客户端↔CF 已是 TLS，不能再跳 https，
// 否则 https→CF→回源 http→301→… 无限循环（症状：全部动态端点 301 自循环、
// 客户端报 Too many follow-up requests）。仅当请求确实带 CF 标记时才信任该头。
$bootstrapHost = strtolower((string)($_SERVER['HTTP_HOST'] ?? ''));
$bootstrapViaCf = !empty($_SERVER['HTTP_CF_CONNECTING_IP']) || !empty($_SERVER['HTTP_CF_RAY']);
$bootstrapIsHttps = !empty($_SERVER['HTTPS'])
    || ($bootstrapViaCf && strtolower((string)($_SERVER['HTTP_X_FORWARDED_PROTO'] ?? '')) === 'https');
if (!$bootstrapIsHttps && ($bootstrapHost === 'aiapi.yiqit.top' || str_ends_with($bootstrapHost, '.aiapi.yiqit.top'))) {
    header('Location: https://' . $bootstrapHost . ($_SERVER['REQUEST_URI'] ?? '/'), true, 301);
    exit;
}

error_reporting(E_ALL);
ini_set('display_errors', '0');

// ---------- 安全响应头（代码内统一输出，不依赖 nginx/服务器配置） ----------
// 覆盖所有 PHP 响应；纯静态 HTML 页面由各页 <head> 中的 <meta> 补充
if (!headers_sent()) {
    header('X-Content-Type-Options: nosniff');
    header('X-Frame-Options: SAMEORIGIN');
    header('Referrer-Policy: strict-origin-when-cross-origin');
}

$GLOBALS['config'] = require __DIR__ . '/config.php';
$cfg = $GLOBALS['config'];

date_default_timezone_set($cfg['timezone'] ?? 'Asia/Shanghai');

// 统一调试开关 + 全局错误捕获：必须紧跟 config 之后、其余业务库之前，
// 否则业务库自身加载失败时抓不到错误（见 common/debug.php 文件头）。
require_once __DIR__ . '/debug.php';
debug_boot();

require_once __DIR__ . '/functions.php';
require_once __DIR__ . '/crypt.php';
require_once __DIR__ . '/db.php';
require_once __DIR__ . '/migrate.php';
require_once __DIR__ . '/users.php';
require_once __DIR__ . '/auth.php';
require_once __DIR__ . '/limit.php';
require_once __DIR__ . '/redis.php';

// 安装锁检查：未安装则跳转安装向导
$lockFile = dirname(__DIR__) . '/install/install.lock';
$isInstall = strpos($_SERVER['SCRIPT_NAME'] ?? '', '/install/') === 0;
if (!is_file($lockFile)) {
    if (!$isInstall) {
        go_local('/install/index.php');
    }
} elseif ($isInstall) {
    // 已安装还访问安装页：提示（install/index.php 自己处理询问模式）
}

// 仅在真正需要数据库的页面初始化连接（懒加载，见 db.php）
