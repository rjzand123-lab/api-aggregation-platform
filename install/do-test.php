<?php
/**
 * 安装 - 测试连接处理
 * 被 install/do.php require。仅未安装状态允许测试。
 * 需要的变量（由 do.php 提供）：$installed
 */
declare(strict_types=1);

if (($_GET['action'] ?? '') !== 'test') {
    return;
}

if ($installed) {
    http_response_code(403);
    exit('系统已安装，测试连接已禁用');
}
header('Content-Type: application/json; charset=utf-8');
$tHost = trim((string)($_POST['db_host'] ?? ''));
$tPort = (int)($_POST['db_port'] ?? 3306);
$tName = trim((string)($_POST['db_name'] ?? ''));
$tUser = trim((string)($_POST['db_user'] ?? ''));
$tPass = (string)($_POST['db_pass'] ?? '');

if (!preg_match('/^[A-Za-z0-9_]+$/', $tName)) {
    echo json_encode(['ok' => false, 'message' => '数据库名只能包含字母数字和下划线']);
    exit;
}
try {
    $pdo = new PDO(
        sprintf('mysql:host=%s;port=%d;charset=utf8mb4', $tHost, $tPort),
        $tUser, $tPass,
        [PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION, PDO::ATTR_TIMEOUT => 5]
    );
} catch (Throwable $e) {
    echo json_encode(['ok' => false, 'message' => '连接失败：' . $e->getMessage()]);
    exit;
}
// 检查能否使用目标库（不存在也没关系，正式安装会自动创建）
try {
    $pdo->exec("USE `{$tName}`");
    echo json_encode(['ok' => true, 'message' => "连接成功，可访问数据库 {$tName}"]);
} catch (Throwable $e) {
    echo json_encode(['ok' => true, 'message' => "连接成功；数据库 {$tName} 不存在或无权访问（正式安装时会自动创建）"]);
}
exit;
