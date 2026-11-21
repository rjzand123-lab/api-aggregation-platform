<?php
/**
 * API 源缓存与查询（APCu 5s → Redis 60s → DB）
 */
declare(strict_types=1);

if (!function_exists('db_has_column')) {
    /** 判断列是否存在（information_schema 参数化查询） */
    function db_has_column(string $table, string $column): bool
    {
        $stmt = db()->prepare('SELECT COUNT(*) FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = ? AND column_name = ?');
        $stmt->execute([$table, $column]);
        return (int)$stmt->fetchColumn() > 0;
    }
}

if (!function_exists('db_has_table')) {
    /** 判断表是否存在（参数化查询） */
    function db_has_table(string $table): bool
    {
        $stmt = db()->prepare('SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = DATABASE() AND table_name = ?');
        $stmt->execute([$table]);
        return (int)$stmt->fetchColumn() > 0;
    }
}

function sources_enabled(): array
{
    if (apcu_avail()) {
        $v = apcu_fetch('sources_enabled');
        if ($v !== false) return $v;
    }
    
    $r = redis();
    if ($r) {
        try {
            $cached = $r->get('sources_enabled');
            if ($cached !== false) {
                $rows = json_decode($cached, true) ?: [];
                if (apcu_avail()) { try { apcu_store('sources_enabled', $rows, 5); } catch (\Throwable $e) {} }
                return $rows;
            }
        } catch (\Throwable $e) {}
    }
    
    $rows = db()->query('SELECT * FROM api_sources WHERE status = 1 ORDER BY priority ASC, id ASC')->fetchAll();
    if ($r) {
        try { $r->setex('sources_enabled', 60, json_encode($rows, JSON_UNESCAPED_UNICODE)); } catch (\Throwable $e) {}
    }
    if (apcu_avail()) { try { apcu_store('sources_enabled', $rows, 5); } catch (\Throwable $e) {} }
    return $rows;
}

function sources_for_user(?int $userId): array
{
    $all = sources_enabled();
    if ($userId === null) {
        return array_values(array_filter($all, static fn($s) => ($s['user_id'] ?? null) === null));
    }
    
    $own = [];
    $global = [];
    foreach ($all as $s) {
        $suid = $s['user_id'] ?? null;
        if ($suid !== null && (int)$suid === $userId) {
            $own[] = $s;
        } elseif ($suid === null) {
            $global[] = $s;
        }
    }
    return array_merge($own, $global);
}
