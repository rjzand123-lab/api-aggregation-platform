<?php
/**
 * 存量数据一次性归一：把「仅大小写不同」的模型名合并到目录写法
 *
 * 背景：Trae 这类渠道上报的是上游内部 ID（DeepSeek-V4-Flash），而别的渠道用
 * 小写（deepseek-v4-flash）。目录的唯一索引本来就大小写不敏感（两者已是同一行），
 * 但 api_sources.models / model_meta.model_id 仍保留原写法，导致渠道统计、路由索引、
 * 列表去重各算各的。本迁移把存量行归一（原写法写进 model_map，转发时还原）。
 *
 * 幂等：归一后再次执行不会产生变化。由 migrate_db() 在版本升级时调用一次。
 *
 * 关联：common/model-identity.php、common/migrate.php、common/relay-cron.php（无关）。
 */
declare(strict_types=1);

require_once __DIR__ . '/model-identity.php';

/** 执行归一（源 + 模型标签），最后重建 abilities 路由索引 */
function migrate_model_identity(): void
{
    $catalog = model_catalog_all();

    // 1) 源：models / vision_models / model_map
    foreach (db()->query('SELECT id, models, vision_models, model_map FROM api_sources')->fetchAll() as $r) {
        [$models, $vision, $map] = model_identity_json(
            (string)$r['models'],
            (string)$r['vision_models'],
            (string)$r['model_map']
        );
        if ($models !== (string)$r['models'] || $vision !== (string)$r['vision_models'] || $map !== (string)$r['model_map']) {
            db()->prepare('UPDATE api_sources SET models = ?, vision_models = ?, model_map = ? WHERE id = ?')
                ->execute([$models, $vision, $map, (int)$r['id']]);
        }
    }

    // 2) model_meta：model_id 归一；同源已有归一后的行则删掉旧行，避免重复标签
    foreach (db()->query('SELECT id, source_id, model_id FROM model_meta')->fetchAll() as $row) {
        $canonical = model_identity_canonical((string)$row['model_id'], $catalog);
        if ($canonical === null || $canonical === (string)$row['model_id']) {
            continue;
        }
        $st = db()->prepare('SELECT id FROM model_meta WHERE source_id = ? AND model_id = ? LIMIT 1');
        $st->execute([(int)$row['source_id'], $canonical]);
        $exists = $st->fetchColumn();
        if ($exists !== false) {
            db()->prepare('DELETE FROM model_meta WHERE id = ?')->execute([(int)$row['id']]);
        } else {
            db()->prepare('UPDATE model_meta SET model_id = ? WHERE id = ?')->execute([$canonical, (int)$row['id']]);
        }
    }

    // 3) 清理历史「显示名当模型名」导入产生的空壳目录行：它们没有任何渠道/请求/价格，
    //    却和真实模型并排出现在模型管理里（如 deepseek-v4.1-flash = flash 的 IDE 显示名）。
    //    处理成别名再删行：旧写法仍可解析，列表里不再重复。
    migrate_model_identity_cleanup();

    // 4) abilities 是按模型名精确匹配的物化索引，改名后必须整体重建
    require_once __DIR__ . '/abilities.php';
    abilities_rebuild(null);
}

/**
 * 已知的历史显示名/旧名 → 真实模型名映射（来自本项目 Trae 兜底名单与 SOLO 旧命名）。
 * 只处理「零引用」的空壳目录行：有渠道/请求/价格/别名的行一律不动。
 */
function migrate_model_identity_cleanup(): void
{
    $map = [
        'deepseek-v4.1-flash'         => 'deepseek-v4-flash',   // Trae IDE 显示名
        'DeepSeek-V4-Flash-Official'  => 'deepseek-v4-flash',   // 旧 SOLO 兜底名
        'DeepSeek-V4-Pro-Official'    => 'DeepSeek-V4-Pro',     // 旧 SOLO 兜底名
    ];
    $catalog = model_catalog_all();
    foreach ($map as $old => $new) {
        $oldRow = $catalog[$old] ?? null;
        if ($oldRow === null || !isset($catalog[$new])) {
            continue;
        }
        $q = static fn(string $sql) => (int)db()->query($sql)->fetchColumn();
        $quote = static fn(string $v): string => (string)db()->quote($v);
        // 有引用就保留（宁可留一行，也不误删仍有数据的模型）
        if ($q('SELECT COUNT(*) FROM request_logs WHERE model = ' . $quote($old)) > 0
            || $q('SELECT COUNT(*) FROM price_rules WHERE model = ' . $quote($old)) > 0
            || $q('SELECT COUNT(*) FROM model_aliases WHERE model_name = ' . $quote($old)) > 0) {
            continue;
        }
        db()->prepare('INSERT IGNORE INTO model_aliases (alias, model_name) VALUES (?, ?)')->execute([$old, $new]);
        db()->prepare('DELETE FROM model_catalog WHERE model_name = ?')->execute([$old]);
    }
}
