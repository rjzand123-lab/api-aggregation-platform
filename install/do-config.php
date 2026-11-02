<?php
/**
 * 安装 - 配置生成：写入 config.php、安装锁、加密密钥
 * 被 install/do.php require。
 * 需要的变量（由 do.php 提供）：$db_host, $db_port, $db_name, $db_user, $db_pass,
 *   $admin_user, $admin_pass, $installed, $configFile, $lockFile, $err()
 */
declare(strict_types=1);

// 生成管理员密码哈希（Argon2id，仅写入 admins 表；config.php 不再保存认证凭据）
$passHash = ($installed && ($_POST['db_host'] ?? '') === '')
    ? (string)($oldCfg['admin']['pass_hash'] ?? '')          // 沿用旧哈希（旧 bcrypt 由懒迁移升级）
    : password_hash($admin_pass, PASSWORD_ARGON2ID);         // 新设/重设密码
$cfgArr = [
    'db' => [
        'host' => $db_host, 'port' => $db_port, 'name' => $db_name,
        'user' => $db_user, 'pass' => $db_pass, 'charset' => 'utf8mb4',
    ],
    'limits' => ['source_minute' => 60],
    'timezone' => 'Asia/Shanghai',
    'version' => '1.2.0',
];
$cfgContent = "<?php\n/** 集中配置文件（由安装系统生成） */\nreturn " . var_export($cfgArr, true) . ";\n";
if (file_put_contents($configFile, $cfgContent) === false) {
    $err('写入 common/config.php 失败，请检查目录权限');
}

// 管理员凭据迁库：写入 admins 表（认证唯一来源；config.php admin 段为废弃残留不再写入）
try {
    $pdo = new PDO(
        "mysql:host={$db_host};port={$db_port};dbname={$db_name};charset=utf8mb4",
        $db_user, $db_pass,
        [PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION]
    );
    $pdo->exec('CREATE TABLE IF NOT EXISTS admins (id INT UNSIGNED AUTO_INCREMENT PRIMARY KEY, username VARCHAR(50) NOT NULL, pass_hash VARCHAR(255) NOT NULL, enabled TINYINT NOT NULL DEFAULT 1, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, UNIQUE KEY uk_username (username)) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT=\'管理员\'');
    // 凭据非空才写入：二次升级时旧 config 已无 admin 段（passHash 为空），admins 表由数据库自行管理，避免插入空凭据脏行
    if ($admin_user !== '' && $passHash !== '') {
        $pdo->prepare('INSERT INTO admins (username, pass_hash, enabled) VALUES (?, ?, 1) ON DUPLICATE KEY UPDATE pass_hash = VALUES(pass_hash), enabled = 1')
            ->execute([$admin_user, $passHash]);
    }
} catch (Throwable $e) {
    $err('写入管理员账号失败：' . $e->getMessage());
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
