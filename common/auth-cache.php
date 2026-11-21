<?php
/**
 * 认证缓存辅助：APCu(L1)/Redis(L2) 三级缓存读写 + user 恢复
 * 由 auth.php 的 auth_bearer() 调用；缓存命中返回完整记录（含 user），否则返回 null 走 DB。
 */
declare(strict_types=1);

/**
 * 从缓存数据恢复 user 子对象（缓存不存 user 避免冗余）：
 * 绑定用户则查库并校验存在；用户被禁用/删除返回 null（密钥失效，与记录缺失同义）
 */
function auth_resolve_user(?array $data): ?array
{
    if ($data === null) {
        return null;
    }
    if (!empty($data['user_id'])) {
        $data['user'] = user_by_id((int)$data['user_id']);
        if ($data['user'] === null) {
            return null; // 用户被禁用/删除，密钥失效
        }
    } else {
        $data['user'] = null; // user_id 为空 = 超级密钥（不绑定用户），全权限
    }
    return $data;
}

/**
 * 从 L1 APCu / L2 Redis 读取认证缓存；命中返回记录（含 user），未命中返回 null 走 DB。
 * APCu/Redis 存 null 均表示「无效密钥标记」，同样返回 null（调用方据此短路拒绝）。
 */
function auth_cache_get(string $keyHash, string $apcuKey): ?array
{
    if (apcu_avail()) {
        try {
            $v = apcu_fetch($apcuKey);
            if ($v !== false) {
                return $v === null ? null : auth_resolve_user($v); // null=缓存的无效密钥标记
            }
        } catch (Throwable $e) {}
    }
    $r = redis();
    if ($r) {
        try {
            $cached = $r->get('auth:' . $keyHash);
            if ($cached !== false) {
                $data = json_decode($cached, true);
                if ($data === null) {
                    return null; // 缓存的 null 标记（密钥无效）
                }
                $data = auth_resolve_user($data);
                if ($data === null) {
                    return null;
                }
                // 回填 APCu（仅缓存不带 user 的副本）
                if (apcu_avail()) {
                    try {
                        $d = $data;
                        unset($d['user']);
                        apcu_store($apcuKey, $d, 10);
                    } catch (Throwable $e) {}
                }
                return $data;
            }
        } catch (Throwable $e) { /* Redis 异常，降级走 DB */ }
    }
    return null;
}

/**
 * 写入认证缓存（APCu 10s + Redis 15s；user 对象不序列化进缓存）
 * @param ?Redis $r Redis 连接（可能为 null 表示不可用）
 */
function auth_cache_store(string $keyHash, string $apcuKey, array $row, $r): void
{
    $toCache = $row;
    unset($toCache['user']);
    if (apcu_avail()) {
        try { apcu_store($apcuKey, $toCache, 10); } catch (Throwable $e) {}
    }
    if ($r) {
        try { $r->setex('auth:' . $keyHash, 15, json_encode($toCache, JSON_UNESCAPED_UNICODE)); } catch (Throwable $e) {}
    }
}

/**
 * 缓存无效密钥（APCu 3s + Redis 5s，防止暴力枚举时反复查库）
 * @param string $apcuKey 完整键名（'auth:xxx'，调用方已拼好前缀）
 * @param ?Redis $r Redis 连接（可能为 null 表示不可用）
 */
function auth_cache_negative(string $apcuKey, $r): void
{
    if (apcu_avail()) {
        try { apcu_store($apcuKey, null, 3); } catch (Throwable $e) {}
    }
    if ($r) {
        // 注意：$apcuKey 已含 'auth:' 前缀，Redis 键必须与 auth_cache_get 的读取键一致
        // （历史 bug：此处写成 'auth:' . $apcuKey 产生 'auth:auth:xxx'，Redis 负缓存永不命中）
        try { $r->setex($apcuKey, 5, 'null'); } catch (Throwable $e) {}
    }
}