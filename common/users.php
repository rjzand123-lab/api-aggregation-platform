<?php
/**
 * 用户系统：登录/查询/等级权限判断
 * 用户创建两条路径：管理员后台 user_create，或前台自助注册（common/register.php，开关项默认关闭）
 * 等级 level: 0=普通 1=中等 2=最高 —— 决定用户能创建哪种密钥类型
 * 密钥 key_type: 0=免费 1=中等 2=高级 3=通用 4=付费 5=全权限 —— 严格对应源 tier，NULL=超级密钥(全权限)
 * 规则：密钥类型 必须等于 源 tier 才能路由（免费密钥只能调免费模型，防止混用）
 * 通用密钥(3)：仅限免费/中等/高级档位（不含付费），最高等级用户可创建
 * 付费密钥(4)：仅管理员后台创建，用户前端不可选
 * 全权限密钥(5)：仅管理员后台创建，可跨全档位调用
 */
declare(strict_types=1);

require_once __DIR__ . '/user-levels.php';

/**
 * 从密钥行取「可调用档位掩码」。
 * 新库有 key_tiers 列（多选结果）；旧行/未迁移时按单档位 key_type 推导，保证升级窗口内不误判。
 * 反代密钥(6) 与普通档位无关，返回 0；超级密钥(key_type=NULL) 返回 15 全档位。
 */
function key_tier_mask(array $key): int
{
    if (isset($key['key_tiers']) && $key['key_tiers'] !== null && $key['key_tiers'] !== '') {
        return (int)$key['key_tiers'];
    }
    $kt = $key['key_type'] ?? null;
    if ($kt === null) {
        return 15;
    }
    return match ((int)$kt) {
        0 => 1, 1 => 2, 2 => 4, 3 => 7, 4 => 8, 5 => 15, 6 => 0, default => 1,
    };
}

/**
 * 档位掩码 → 用于展示/兼容的 key_type 整数。
 * 单档位能一一对应；多档位组合在旧字段里没有精确值，统一记为 3（通用），真正的权限以 key_tiers 为准。
 */
function key_type_from_mask(int $mask): int
{
    return match ($mask) {
        1 => 0, 2 => 1, 4 => 2, 7 => 3, 8 => 4, 15 => 5, default => 3,
    };
}

/** 档位掩码是否允许调用指定 tier（0=免费 1=中等 2=高级 3=付费） */
function key_mask_allows_tier(int $mask, int $tier): bool
{
    if ($tier < 0 || $tier > 3) {
        return false;
    }
    return ($mask & (1 << $tier)) !== 0;
}

/**
 * 密钥类型可访问的源 tier 集合（严格对应）。
 * null=超级密钥 / 5=全权限 可跨全档位；
 * 3=通用密钥 仅限免费/中等/高级档位(tier 0/1/2)；
 * 4=付费密钥 仅可调付费(tier=3)源，普通免费/中等/高级密钥不能碰付费档。
 */
function key_type_allows_tier(?int $keyType, int $tier): bool
{
    if ($keyType === null || $keyType === 5) {
        return true; // 超级密钥（不绑定类型）与全权限密钥(5) 全档位
    }
    if ($keyType === 3) {
        return $tier <= 2; // 通用密钥仅限免费/中等/高级，不含付费
    }
    if ($keyType === 4) {
        return $tier === 3; // 付费密钥只能调付费源
    }
    return (int)$keyType === $tier;
}

/** 用户能创建的最大密钥类型 = 用户等级 */
function user_max_key_type(array $user): int
{
    return (int)$user['level'];
}

/** 用户等级是否允许创建指定密钥类型（0..等级；最高等级 2 额外可创建通用密钥 type=3） */
function user_can_create_key_type(array $user, int $keyType): bool
{
    // 反代类型（6）：反代渠道是高价值通道，默认不对任何用户开放，
    // 由管理员在「用户」页逐个勾选 users.relay_enabled 后才可创建
    // （与「反代源只对反代密钥开放」共同构成双向隔离，见 common/source-perms.php）
    if ($keyType === 6) {
        return (int)($user['relay_enabled'] ?? 0) === 1;
    }
    if ($keyType === 3) {
        return (int)$user['level'] >= 2; // 通用密钥仅最高等级可创建
    }
    if ($keyType === 4 || $keyType === 5) {
        return false; // 付费密钥/全权限密钥只能后台管理员创建，前端用户一律拒绝
    }
    return $keyType >= 0 && $keyType <= user_max_key_type($user);
}

/** 用户等级显示名（五级：初级/中级/高级/赞助/特权，定义在 common/user-levels.php） */
function level_name(int $level): string
{
    return user_level_name($level);
}

/** 密钥类型显示名 */
function key_type_name(?int $keyType): string
{
    return match ($keyType) {
        0      => '免费',
        1      => '中等',
        2      => '高级',
        3      => '通用',
        4      => '付费',
        5      => '全权限',
        6      => '反代',
        default => '全权限',
    };
}

/** 校验用户名密码，成功返回用户数组（含等级/付费开关/enabled） */
function user_login(string $username, string $password): ?array
{
    $stmt = db()->prepare('SELECT * FROM users WHERE username = ?');
    $stmt->execute([trim($username)]);
    $u = $stmt->fetch();
    // 用户不存在时也执行一次 bcrypt 校验（固定 dummy 哈希），避免响应时间差异暴露用户名是否存在
    $hash = $u ? (string)$u['pass_hash'] : '$2y$10$92IXUNpkjO0rOQ5byMi.Ye4oKoEa3Ro9llC/.og/at2.uheWG/igi';
    if (!$u || !password_verify($password, $hash)) {
        return null;
    }
    if ((int)$u['enabled'] !== 1) {
        return null;
    }
    // 懒迁移：登录成功且仍是旧算法 → 用本次明文密码升级为 Argon2id 并写回
    if (strncmp($hash, '$argon2id$', 10) !== 0) {
        db()->prepare('UPDATE users SET pass_hash = ? WHERE id = ?')
           ->execute([password_hash($password, PASSWORD_ARGON2ID), (int)$u['id']]);
    }
    return $u;
}

/** 按ID查用户（enabled=1），不存在返回 null */
function user_by_id(int $id): ?array
{
    $stmt = db()->prepare('SELECT * FROM users WHERE id = ? AND enabled = 1');
    $stmt->execute([$id]);
    return $stmt->fetch() ?: null;
}

/** 用户已生成的有效密钥数 */
function user_key_count(int $userId): int
{
    $stmt = db()->prepare('SELECT COUNT(*) FROM client_keys WHERE user_id = ?');
    $stmt->execute([$userId]);
    return (int)$stmt->fetchColumn();
}

/** 用户当天请求数（按全部密钥汇总） */
function user_used_today(int $userId): int
{
    $stmt = db()->prepare(
        'SELECT COUNT(*) FROM request_logs r
         JOIN client_keys k ON k.id = r.client_key_id
         WHERE k.user_id = ? AND r.created_at >= CURDATE()'
    );
    $stmt->execute([$userId]);
    return (int)$stmt->fetchColumn();
}
