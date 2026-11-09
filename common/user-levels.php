<?php
/**
 * 用户等级 / 密钥档位 / 限速 的唯一配置源。
 *
 * 五级（users.level）：
 *   0 初级：公共源免费档
 *   1 中级：+ 中等档
 *   2 高级：+ 高级档
 *   3 赞助：公共源同上（不含付费），另可独占一条管理员绑定的上游源（免费赞助=免费源，付费赞助=付费源）
 *   4 特权：全部档位（含公共付费）+ 不受限速
 *
 * 档位掩码（client_keys.key_tiers，一个密钥可同时勾多个档位）：
 *   免费=1  中等=2  高级=4  付费=8
 *
 * 限速数值在这里集中配置；后台改配置时也回写这里或走 settings 覆盖（见 level_rpm/level_conc）。
 * 改数字只改 tier_level_defs() 一处，不要散落到业务代码。
 */
declare(strict_types=1);

require_once __DIR__ . '/settings.php';
require_once __DIR__ . '/redis.php';

/** 等级定义：name=显示名, tiers=可勾公共档位掩码, rpm=每分钟请求上限(0=不限), conc=并发上限(0=不限) */
function user_level_defs(): array
{
    return [
        0 => ['name' => '初级', 'tiers' => 1,  'rpm' => 10, 'conc' => 2],
        1 => ['name' => '中级', 'tiers' => 3,  'rpm' => 20, 'conc' => 3],
        2 => ['name' => '高级', 'tiers' => 7,  'rpm' => 30, 'conc' => 4],
        3 => ['name' => '赞助', 'tiers' => 7,  'rpm' => 40, 'conc' => 5],
        4 => ['name' => '特权', 'tiers' => 15, 'rpm' => 0,  'conc' => 0],
    ];
}

/** 等级是否合法（0..4） */
function user_level_valid(int $level): bool
{
    return isset(user_level_defs()[$level]);
}

/** 等级显示名（未知等级回退「未知」） */
function user_level_name(int $level): string
{
    return user_level_defs()[$level]['name'] ?? '未知';
}

/** 该等级可勾选的公共档位掩码 */
function user_level_tier_mask(int $level): int
{
    return (int)(user_level_defs()[$level]['tiers'] ?? 1);
}

/**
 * 每分钟请求上限（0=不限）。settings 里 level_rpm_<等级> 可覆盖，方便后台调数字不动代码。
 */
function user_level_rpm(int $level): int
{
    $def = user_level_defs()[$level]['rpm'] ?? 0;
    $override = setting_get('level_rpm_' . $level, '');
    return $override === '' ? (int)$def : max(0, (int)$override);
}

/** 并发上限（0=不限），settings 里 level_conc_<等级> 可覆盖 */
function user_level_conc(int $level): int
{
    $def = user_level_defs()[$level]['conc'] ?? 0;
    $override = setting_get('level_conc_' . $level, '');
    return $override === '' ? (int)$def : max(0, (int)$override);
}

/** 掩码 → 档位数组，如 3 → [0,1]，供前端复选回显 */
function tier_mask_to_array(int $mask): array
{
    $out = [];
    foreach ([0 => 1, 1 => 2, 2 => 4, 3 => 8] as $tier => $bit) {
        if (($mask & $bit) !== 0) {
            $out[] = $tier;
        }
    }
    return $out;
}

/** 档位数组 → 掩码；忽略非法项（只接受 0..3 的整数） */
function tier_array_to_mask(array $tiers): int
{
    $mask = 0;
    foreach ($tiers as $t) {
        $t = (int)$t;
        if ($t >= 0 && $t <= 3) {
            $mask |= (1 << $t);
        }
    }
    return $mask;
}

/**
 * 取用户等级（网关热路径用，带 APCu 10s → Redis 30s → DB 三级缓存）。
 * 不直接查库的原因：每个 /v1 请求都要判定限速档位，主键查询虽快也会形成热点。
 * 超级密钥（userId 为空）= 特权（4），不受档位限制。
 */
function user_level_of(?int $userId): int
{
    if ($userId === null || $userId <= 0) {
        return 4;
    }
    $key = 'ulvl:' . $userId;
    if (apcu_avail()) {
        try {
            $v = apcu_fetch($key);
            if ($v !== false) {
                return (int)$v;
            }
        } catch (Throwable $e) {}
    }
    $r = redis();
    if ($r) {
        try {
            $cached = $r->get($key);
            if ($cached !== false) {
                $lv = (int)$cached;
                if (apcu_avail()) { try { apcu_store($key, $lv, 10); } catch (Throwable $e) {} }
                return $lv;
            }
        } catch (Throwable $e) {}
    }
    $stmt = db()->prepare('SELECT level FROM users WHERE id = ? LIMIT 1');
    $stmt->execute([$userId]);
    $v = $stmt->fetchColumn();
    $lv = ($v === false || $v === null) ? 0 : (int)$v;
    if ($r) { try { $r->setex($key, 30, (string)$lv); } catch (Throwable $e) {} }
    if (apcu_avail()) { try { apcu_store($key, $lv, 10); } catch (Throwable $e) {} }
    return $lv;
}

/** 等级变更后主动失效缓存（管理端改等级/停用用户时调用） */
function user_level_forget(int $userId): void
{
    if ($userId <= 0) {
        return;
    }
    $key = 'ulvl:' . $userId;
    $r = redis();
    if ($r) { try { $r->del($key); } catch (Throwable $e) {} }
    if (apcu_avail()) { try { apcu_delete($key); } catch (Throwable $e) {} }
}
