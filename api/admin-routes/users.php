<?php
/** 用户管理路由 */
declare(strict_types=1);

require_once __DIR__ . '/../../common/register.php'; // 复用统一密码基线 register_validate_password()

if ($route === 'users') {
    $users = db()->query('SELECT id, username, level, balance, granted_balance, granted_expire_at, allow_paid, enabled, relay_enabled, created_at FROM users ORDER BY id DESC')->fetchAll();
    // 接入源数量：一次聚合查出来，避免每个用户各查一次（N+1）
    $srcCounts = [];
    foreach (db()->query('SELECT user_id, COUNT(*) AS n FROM api_sources WHERE user_id IS NOT NULL GROUP BY user_id') as $r) {
        $srcCounts[(int)$r['user_id']] = (int)$r['n'];
    }
    foreach ($users as &$u) {
        $u['level_name'] = level_name((int)$u['level']);
        $u['key_count']  = user_key_count((int)$u['id']);
        // 前端 admin-users.js 读的是 key_n / source_n（历史命名），两个名字都给，
        // 否则「密钥数」「接入源」两列恒显示 0 / —（2026-11-02 修复）
        $u['key_n']      = $u['key_count'];
        $u['source_n']   = $srcCounts[(int)$u['id']] ?? 0;
        // 反代权限（是否允许该用户创建反代类型密钥，默认关）
        $u['relay_enabled'] = (int)($u['relay_enabled'] ?? 0) === 1;
    }
    unset($u);
    api_ok(['users' => $users]);
}

if ($route === 'user_sources') {
    $uid = (int)($_GET['uid'] ?? $_GET['user_id'] ?? 0);
    if ($uid <= 0) { api_err('用户 ID 无效'); }
    $sources = db()->prepare('SELECT * FROM api_sources WHERE user_id = ? ORDER BY priority ASC, id ASC');
    $sources->execute([$uid]);
    api_ok(['sources' => $sources->fetchAll()]);
}

if ($route === 'user_create') {
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $b = api_body();
    $username = trim((string)($b['username'] ?? ''));
    // 与前台注册同一用户名基线（3-50 位字母数字下划线短横线中文）
    if (register_validate_username($username) !== null) { api_err(register_validate_username($username)); }
    $password = (string)($b['password'] ?? '');
    // 与前台注册同一密码基线：≥8 位且含字母数字
    if (register_validate_password($password) !== null) { api_err('密码须为 8-72 位且同时包含字母和数字'); }
    $level = max(0, min(4, (int)($b['level'] ?? 0))); // 0=初级 1=中级 2=高级 3=赞助 4=特权
    $pass_hash = password_hash($password, PASSWORD_ARGON2ID);
    try {
        $stmt = db()->prepare('INSERT INTO users (username, pass_hash, level) VALUES (?, ?, ?)');
        $stmt->execute([$username, $pass_hash, $level]);
        api_ok(['id' => (int)db()->lastInsertId()]);
    } catch (\PDOException $e) {
        if ($e->getCode() === '23000') {
            api_err('用户名已存在');
        }
        throw $e;
    }
}

if ($route === 'user_set_level' || $route === 'user_toggle' || $route === 'user_reset_pass' || $route === 'user_relay_toggle') {
    api_csrf();
    if ($method !== 'POST') { api_err('仅支持 POST', 405); }
    $b = api_body();
    $id = (int)($b['id'] ?? 0);
    if ($id <= 0) { api_err('ID 无效'); }
    // 先确认用户存在（UPDATE 值未变化时 rowCount 也是 0，不能拿它判断存在性）
    $has = db()->prepare('SELECT id FROM users WHERE id = ?');
    $has->execute([$id]);
    if (!$has->fetch()) { api_err('用户不存在', 404); }

    if ($route === 'user_set_level') {
        $level = max(0, min(4, (int)($b['level'] ?? 0))); // 0=初级 1=中级 2=高级 3=赞助 4=特权
        db()->prepare('UPDATE users SET level = ? WHERE id = ?')->execute([$level, $id]);
        user_level_forget($id); // 等级缓存立即失效，限速档位下一请求即生效
    } elseif ($route === 'user_toggle') {
        // users 表启用开关列是 enabled（无 status 列）
        $stmt = db()->prepare('SELECT enabled FROM users WHERE id = ?');
        $stmt->execute([$id]);
        $cur = (int)$stmt->fetchColumn();
        db()->prepare('UPDATE users SET enabled = ? WHERE id = ?')->execute([$cur === 1 ? 0 : 1, $id]);
    } elseif ($route === 'user_relay_toggle') {
        // 反代权限开关：决定该用户能否创建「反代」类型密钥（反代源只对反代密钥开放）
        $stmt = db()->prepare('SELECT relay_enabled FROM users WHERE id = ?');
        $stmt->execute([$id]);
        $cur = (int)$stmt->fetchColumn();
        db()->prepare('UPDATE users SET relay_enabled = ? WHERE id = ?')->execute([$cur === 1 ? 0 : 1, $id]);
    } elseif ($route === 'user_reset_pass') {
        $newPass = (string)($b['password'] ?? '');
        if (register_validate_password($newPass) !== null) { api_err('新密码须为 8-72 位且同时包含字母和数字'); }
        $pass_hash = password_hash($newPass, PASSWORD_ARGON2ID);
        db()->prepare('UPDATE users SET pass_hash = ? WHERE id = ?')->execute([$pass_hash, $id]);
    }
    api_ok();
}
