<?php
/**
 * 执行安装
 * 1) 校验输入
 * 2) 连接数据库并执行 schema.sql
 * 3) 生成 common/config.php
 * 4) 生成 install/install.lock
 * 拆分：do-test.php 测试连接处理 · do-config.php 配置/锁/密钥生成
 */
declare(strict_types=1);

// 内网 IP 白名单守卫：仅局域网私网段可执行安装（公网/回环来源一律 403）
require __DIR__ . '/_guard.php';

error_reporting(E_ALL);
// 仅未安装阶段回显错误便于排障；已安装后关闭，避免泄露内部信息
ini_set('display_errors', is_file(__DIR__ . '/install.lock') ? '0' : '1');

$lockFile = __DIR__ . '/install.lock';
$installed = is_file($lockFile);
$configFile = dirname(__DIR__) . '/common/config.php';

// ---------- 「测试连接」：只读检测，不建库、不写文件、不改状态 ----------
require __DIR__ . '/do-test.php';

// 校验输入
$mode     = $_POST['mode'] ?? ($installed ? 'upgrade' : '');
$db_host  = trim((string)($_POST['db_host'] ?? ''));
$db_port  = (int)($_POST['db_port'] ?? 3306);
$db_name  = trim((string)($_POST['db_name'] ?? ''));
$db_user  = trim((string)($_POST['db_user'] ?? ''));
$db_pass  = (string)($_POST['db_pass'] ?? '');
$admin_user = trim((string)($_POST['admin_user'] ?? ''));
$admin_pass = (string)($_POST['admin_pass'] ?? '');
$admin_pass2 = (string)($_POST['admin_pass2'] ?? '');

/** 站内跳转：仅允许跳转到本站固定路径（index.php），杜绝开放重定向 */
function redirect_local(string $path): never {
    if (!preg_match('#^index\.php(\?|$)#', $path)) { http_response_code(400); exit('非法跳转目标'); }
    http_response_code(303);
    $safe = htmlspecialchars($path, ENT_QUOTES, 'UTF-8');
    echo '<!DOCTYPE html><html lang="zh-CN"><head><meta charset="UTF-8"><meta http-equiv="refresh" content="0;url=' . $safe . '"></head><body style="font-family:sans-serif;padding:40px;text-align:center;">正在跳转，若未跳转请<a href="' . $safe . '">点击这里</a>。</body></html>';
    exit;
}

$err = function (string $msg) use ($installed): never {
    redirect_local('index.php?err=' . urlencode($msg));
};

// ---------- 重装/清库授权校验 ----------
if ($installed) {
    if (PHP_SAPI === 'cli') {
        $err('命令行不允许重装/覆盖');
    }
    require_once dirname(__DIR__) . '/common/bootstrap.php';
    session_name(ADMIN_SESSION_NAME);
    session_start_safe();
    if (empty($_SESSION['admin_uid'])) {
        http_response_code(403);
        exit('系统已安装，重装/覆盖需管理员登录后操作');
    }
}

if ($mode === '') {
    $err('安装模式未指定');
}
if (!in_array($mode, ['upgrade', 'fresh'], true)) {
    $err('非法安装模式');
}

// 已安装且表单未重填数据库配置时，沿用 common/config.php 里的旧值
if ($installed && ($_POST['db_host'] ?? '') === '') {
    $oldCfg = is_file($configFile) ? (require $configFile) : [];
    $oldDb = $oldCfg['db'] ?? [];
    $db_host = (string)($oldDb['host'] ?? 'localhost');
    $db_port = (int)($oldDb['port'] ?? 3306);
    $db_name = (string)($oldDb['name'] ?? '');
    $db_user = (string)($oldDb['user'] ?? '');
    $db_pass = (string)($oldDb['pass'] ?? '');
    $admin_user = (string)($oldCfg['admin']['user'] ?? 'admin');
    $admin_pass = $admin_pass2 = 'keep-unchanged-0000'; // 未重填时保留原哈希
}

if ($db_host === '' || $db_name === '' || $db_user === '') {
    $err('请填写完整的数据库配置');
}
if ($db_port < 1 || $db_port > 65535) {
    $err('数据库端口无效');
}

// 新安装或手动重填：检查管理员账号
if (!$installed || ($_POST['db_host'] ?? '') !== '') {
    if (mb_strlen($admin_pass) < 6) {
        $err('管理员密码至少6位');
    }
    if ($admin_pass !== $admin_pass2) {
        $err('两次密码不一致');
    }
}

// 连接测试（参数绑定保护）
try {
    $dsn = sprintf('mysql:host=%s;port=%d;charset=utf8mb4', $db_host, $db_port);
    $pdo = new PDO($dsn, $db_user, $db_pass, [
        PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION,
    ]);
} catch (Throwable $e) {
    $err('数据库连接失败：' . $e->getMessage());
}

// 创建数据库（使用参数化 name 会失败，数据库名不能参数化；用白名单校验）
if (!preg_match('/^[A-Za-z0-9_]+$/', $db_name)) {
    $err('数据库名只能包含字母数字和下划线');
}
$pdo->exec("CREATE DATABASE IF NOT EXISTS `{$db_name}` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci");
$pdo->exec("USE `{$db_name}`");

// fresh 模式：清空全部数据（先删外键相关表，再重建）
if ($mode === 'fresh') {
    $pdo->exec('SET FOREIGN_KEY_CHECKS = 0');
    foreach (['rate_counters', 'request_logs', 'api_sources', 'client_keys', 'users', 'admins'] as $t) {
        $pdo->exec("DROP TABLE IF EXISTS `{$t}`");
    }
    $pdo->exec('SET FOREIGN_KEY_CHECKS = 1');
}

// 执行 schema.sql
$sql = file_get_contents(__DIR__ . '/schema.sql');
if ($sql === false) {
    $err('schema.sql 读取失败');
}
try {
    // schema.sql 为项目内置静态文件（非用户输入），用 query 执行多语句建表
    $pdo->query($sql);
} catch (Throwable $e) {
    $err('执行建表 SQL 失败：' . $e->getMessage());
}

// 生成配置、安装锁、加密密钥
require __DIR__ . '/do-config.php';

redirect_local('index.php?ok=1');
exit;
