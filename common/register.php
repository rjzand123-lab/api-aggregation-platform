<?php
/**
 * 用户注册：开关（settings 表，仅管理员可写）+ 校验 + 落库 + 审计
 * 硬开关原则：register_enabled() 为 false 时，register 路由无条件 403，
 * 先于 CSRF/限流/参数解析执行——关闭注册不存在任何绕过路径。
 */
declare(strict_types=1);

require_once __DIR__ . '/settings.php';
require_once __DIR__ . '/billing.php'; // 注册赠额入账用

/** 注册开关是否打开（默认关闭；唯一写入口为管理员 register_set 路由） */
function register_enabled(): bool
{
    return setting_get('register_enabled', '0') === '1';
}

/** 校验用户名，合法返回 null，否则返回错误文案 */
function register_validate_username(string $username): ?string
{
    $len = mb_strlen($username, 'UTF-8');
    if ($len < 3 || $len > 50) {
        return '用户名须为 3-50 个字符';
    }
    if (!preg_match('/^[A-Za-z0-9_\-\x{4e00}-\x{9fa5}]+$/u', $username)) {
        return '用户名仅支持字母、数字、下划线、短横线和中文';
    }
    return null;
}

/** 校验密码（≥8 位 ≤72 字节，且同时含字母与数字），合法返回 null */
function register_validate_password(string $password): ?string
{
    if (strlen($password) < 8 || strlen($password) > 72) {
        return '密码须为 8-72 个字符';
    }
    if (!preg_match('/[A-Za-z]/', $password) || !preg_match('/[0-9]/', $password)) {
        return '密码必须同时包含字母和数字';
    }
    return null;
}

/**
 * 创建用户：level 固定 0（普通），绝不信客户端传入的 level/余额等字段；
 * Argon2id 哈希。成功返回 null，失败返回错误文案。
 */
function register_create(string $username, string $password): ?string
{
    $passHash = password_hash($password, PASSWORD_ARGON2ID);
    $db = db();
    $db->beginTransaction();
    try {
        $stmt = $db->prepare('INSERT INTO users (username, pass_hash, level) VALUES (?, ?, 0)');
        $stmt->execute([$username, $passHash]);
        // 注册审计（表不存在则静默跳过，不影响注册主流程）
        $uid = (int)$db->lastInsertId();
        if (db_has_table('user_registrations')) {
            // 真实客户端 IP（支持 CDN 透传，见 common/client-ip.php）
            $ip = function_exists('client_ip') ? client_ip() : (string)($_SERVER['REMOTE_ADDR'] ?? '');
            $db->prepare('INSERT INTO user_registrations (user_id, username, ip) VALUES (?, ?, ?)')
               ->execute([$uid, $username, $ip]);
        }
        // 注册赠额（管理员在系统设置配置 signup_bonus，0=不送；入账为赠送额度）
        $bonus = (float)setting_get('signup_bonus', '0');
        if ($bonus > 0) {
            billing_credit($uid, $bonus, $bonus, 'grant', '注册赠送', 'system');
        }
        $db->commit();
    } catch (\Throwable $e) {
        if ($db->inTransaction()) { $db->rollBack(); }
        if ($e instanceof \PDOException && $e->getCode() === '23000') {
            return '用户名已存在';
        }
        throw $e;
    }
    return null;
}