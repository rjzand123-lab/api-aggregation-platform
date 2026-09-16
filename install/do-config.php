<?php
/**
 * 安装 - 配置生成：写入 config.php、安装锁、加密密钥
 * 被 install/do.php require。
 * 需要的变量（由 do.php 提供）：$db_host, $db_port, $db_name, $db_user, $db_pass,
 *   $admin_user, $admin_pass, $installed, $configFile, $lockFile, $err()
 */
declare(strict_types=1);

// 生成 common/config.php（管理员哈希）
$passHash = ($installed && ($_POST['db_host'] ?? '') === '')
    ? (string)($oldCfg['admin']['pass_hash'] ?? '')          // 沿用旧哈希
    : password_hash($admin_pass, PASSWORD_DEFAULT);          // 新设/重设密码
$cfgArr = [
    'db' => [
        'host' => $db_host, 'port' => $db_port, 'name' => $db_name,
        'user' => $db_user, 'pass' => $db_pass, 'charset' => 'utf8mb4',
    ],
    'admin' => ['user' => $admin_user, 'pass_hash' => $passHash],
    'limits' => ['source_minute' => 60],
    'timezone' => 'Asia/Shanghai',
    'version' => '1.2.0',
];
$cfgContent = "<?php\n/** 集中配置文件（由安装系统生成） */\nreturn " . var_export($cfgArr, true) . ";\n";
if (file_put_contents($configFile, $cfgContent) === false) {
    $err('写入 common/config.php 失败，请检查目录权限');
}

// 生成安装锁（纯标记文件：仅表示「已安装」，内容不参与任何校验）
$lockData = [
    'installed'    => true,
    'version'      => '1.2.0',
    'installed_at' => date('Y-m-d H:i:s'),
    'db_host'      => $db_host,
    'db_name'      => $db_name,
];
file_put_contents($lockFile, json_encode($lockData, JSON_UNESCAPED_UNICODE | JSON_PRETTY_PRINT));

// 生成/保留字段加密密钥（.keys/enc.key，权限 600，nginx 已屏蔽该目录）
$keysDir = dirname(__DIR__) . '/.keys';
$encFile = $keysDir . '/enc.key';
if (!is_file($encFile)) {
    if (!is_dir($keysDir)) {
        @mkdir($keysDir, 0700, true);
    }
    @file_put_contents($encFile, bin2hex(random_bytes(32)));
    @chmod($encFile, 0600);
}
