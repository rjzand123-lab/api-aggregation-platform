<?php
/**
 * 后台入口（目录名可自行修改）：自动判断登录状态
 * 未登录 → 303 跳转 login.html（相对路径，跟随后台目录名）
 * 已登录 → 303 跳转 dashboard.html
 */
declare(strict_types=1);
require_once dirname(__DIR__) . '/common/bootstrap.php';

session_name(ADMIN_SESSION_NAME);
session_start_safe();
if (empty($_SESSION['admin_uid'])) {
    go_local('login.html');
}
go_local('dashboard.html');
