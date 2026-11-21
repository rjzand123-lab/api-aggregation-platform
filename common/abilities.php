<?php
/**
 * 模型×渠道可用索引（abilities 表）
 * 把「某模型有哪些启用源」从每次请求扫描 api_sources.models(JSON) 改成查物化索引，
 * 路由热路径读 abilities（APCu 5s → Redis 30s → DB）。
 * 数据来源：api_sources.status=1 的源；'*' 或坏 JSON 展开为 model_catalog 全部模型。
 * 关联：source-selector.php（消费）、migrate.php 第 33 步、admin 源/模型写后重建钩子。
 * 安全：表列名均为代码内常量，外部值全部参数化绑定。
 */
declare(strict_types=1);

require_once __DIR__ . '/redis.php';
require_once __DIR__ . '/settings.php';

/** Redis TTL（秒）：路由缓存 30s；APCu 仅 5s（其他 worker 收不到主动失效，靠短 TTL 收敛） */
const ABILITIES_TTL_REDIS = 30;
const ABILITIES_TTL_APCU = 5;

/** 目录内全部模型名（'*' 展开用；不看 status，见文件头） */
function abilities_catalog_models(): array
{
    return array_map('strval', db()->query('SELECT model_name FROM model_catalog')->fetchAll(PDO::FETCH_COLUMN));
}

/** 单源展开为 [model_name => true]：'*'/坏 JSON 展开全部目录模型；显式名保留原样（与旧严格比较一致） */
function abilities_expand_models(string $modelsJson, array $catalog): array
{
    $models = json_decode($modelsJson, true);
    $names = [];
    if (!is_array($models) || in_array('*', $models, true)) {
        foreach ($catalog as $m) {
            $names[$m] = true; // 透传源/坏 JSON：旧逻辑支持任意模型
        }
    }
    if (is_array($models)) {
        foreach ($models as $m) {
            // 非字符串/空串/通配符/超长：旧 source_supports 的严格 in_array 永远不会命中具体模型
            if (!is_string($m) || $m === '' || $m === '*' || mb_strlen($m) > 191) {
                continue;
            }
            $names[$m] = true; // 保留原始大小写，与严格比较语义一致
        }
    }
    // 表主键排序规则是 utf8mb4_unicode_ci（大小写不敏感），同一源里大小写不同的同名条目
    // 直接入库会撞主键 → 按小写去重，保留首次出现的原始拼写（严格匹配仍由 source_supports 复核）
    $out = [];
    $seen = [];
    foreach (array_keys($names) as $m) {
        $k = mb_strtolower((string)$m);
        if (isset($seen[$k])) {
            continue;
        }
        $seen[$k] = true;
        $out[(string)$m] = true;
    }
    return $out;
}

/**
 * 从 api_sources 重建索引：先删后插、单事务；全量（$channelId=null）或单渠道。
 * 只为启用源建行（enabled 恒 1）；停用/删除的源由 DELETE 清掉，不保留 enabled=0 的僵尸行。
 * @return int 实际写入行数
 */
function abilities_rebuild(?int $channelId = null): int
{
    $catalog = abilities_catalog_models();
    if ($channelId === null) {
        $sources = db()->query('SELECT id, status, priority, models FROM api_sources')->fetchAll();
    } else {
        $stmt = db()->prepare('SELECT id, status, priority, models FROM api_sources WHERE id = ?');
        $stmt->execute([$channelId]);
        $sources = $stmt->fetchAll();
    }
    $rows = [];
    foreach ($sources as $src) {
        if ((int)$src['status'] !== 1) {
            continue; // 只索引启用源
        }
        foreach (array_keys(abilities_expand_models((string)$src['models'], $catalog)) as $m) {
            $rows[] = [(string)$m, (int)$src['id'], 1, (int)$src['priority']];
        }
    }
    $pdo = db();
    $pdo->beginTransaction();
    try {
        if ($channelId === null) {
            $pdo->exec('DELETE FROM abilities');
        } else {
            $pdo->prepare('DELETE FROM abilities WHERE channel_id = ?')->execute([$channelId]);
        }
        $ins = $pdo->prepare('INSERT INTO abilities (model_name, channel_id, enabled, priority, weight) VALUES (?, ?, ?, ?, 0)');
        foreach ($rows as $r) {
            $ins->execute($r);
        }
        $pdo->commit();
    } catch (\Throwable $e) {
        if ($pdo->inTransaction()) {
            $pdo->rollBack();
        }
        error_log('abilities_rebuild 失败：' . $e->getMessage());
        throw $e;
    }
    abilities_clear_cache(); // 重建成功后主动失效，避免路由读到旧候选
    return count($rows);
}

/** 某模型的候选渠道行（仅 enabled=1，按 priority、channel_id 升序；无则空数组） */
function abilities_lookup(string $model): array
{
    if ($model === '') {
        return [];
    }
    $ck = 'abilities:' . $model;
    if (apcu_avail()) {
        $v = apcu_fetch($ck);
        if (is_array($v)) {
            return $v;
        }
    }
    $r = redis();
    if ($r) {
        try {
            $cached = $r->get($ck);
            if ($cached !== false) {
                $rows = json_decode((string)$cached, true);
                if (is_array($rows)) {
                    if (apcu_avail()) { try { apcu_store($ck, $rows, ABILITIES_TTL_APCU); } catch (\Throwable $e) {} }
                    return $rows;
                }
            }
        } catch (\Throwable $e) {}
    }
    $stmt = db()->prepare('SELECT channel_id, enabled, priority, weight FROM abilities WHERE model_name = ? AND enabled = 1 ORDER BY priority ASC, channel_id ASC');
    $stmt->execute([$model]);
    $rows = [];
    foreach ($stmt->fetchAll() as $row) {
        $rows[] = [
            'channel_id' => (int)$row['channel_id'],
            'enabled'    => (int)$row['enabled'],
            'priority'   => (int)$row['priority'],
            'weight'     => (int)$row['weight'],
        ];
    }
    if ($r) { try { $r->setex($ck, ABILITIES_TTL_REDIS, json_encode($rows)); } catch (\Throwable $e) {} }
    if (apcu_avail()) { try { apcu_store($ck, $rows, ABILITIES_TTL_APCU); } catch (\Throwable $e) {} }
    return $rows;
}

/** 清空 abilities 缓存（本进程 APCu + 跨进程 Redis；重建后调用） */
function abilities_clear_cache(): void
{
    if (apcu_avail()) {
        try {
            $it = null;
            while (apcu_delete(new APCuIterator('/^abilities:/', APCU_ITER_KEY, 100, APCU_LIST_ACTIVE, $it)) !== false) {}
        } catch (\Throwable $e) {}
    }
    $r = redis();
    if (!$r) {
        return;
    }
    try {
        $pref = (string)($GLOBALS['config']['redis']['prefix'] ?? 'aiapi:');
        $it = null;
        do {
            $keys = $r->scan($it, $pref . 'abilities:*', 100);
            if ($keys) {
                // phpredis 的 SCAN 结果带配置前缀，而 del() 会再次自动加前缀 → 先剥前缀再删
                $r->del(...array_map(
                    static fn(string $k): string => str_starts_with($k, $pref) ? substr($k, strlen($pref)) : $k,
                    $keys
                ));
            }
        } while ($it > 0);
    } catch (\Throwable $e) {}
}

/** 路由是否走 abilities 物化索引（settings.route_use_abilities；默认 0=原线性扫描，进程内缓存一次） */
function route_use_abilities(): bool
{
    static $on = null;
    if ($on === null) {
        $on = setting_get('route_use_abilities', '0') === '1';
    }
    return $on;
}

/** abilities 候选渠道 id 集合：[channel_id => true]；开关关闭时不会被调用 */
function selector_ability_ids(string $model): array
{
    $ids = [];
    foreach (abilities_lookup($model) as $row) {
        $cid = (int)($row['channel_id'] ?? 0);
        if ($cid > 0 && (int)($row['enabled'] ?? 0) === 1) {
            $ids[$cid] = true;
        }
    }
    return $ids;
}
