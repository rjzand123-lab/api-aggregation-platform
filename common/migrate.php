<?php
/**
 * 数据库自动迁移（幂等，老库升级用）
 * 探测缺表/缺列则自动补齐，可重复执行、无副作用。
 * 在 admin_begin() 与 v1/index.php 开头调用。
 * 所有表名/列名均为代码内固定常量，参数化调用，无外部输入。
 * 步骤按主题拆分：步骤1-8 在 migrate-steps.php，余额系统在 migrate-billing.php，
 * 其余按域拆到 migrate-columns/settings/model-meta/payload/catalog.php。
 */
declare(strict_types=1);

require_once __DIR__ . '/migrate-steps.php';
require_once __DIR__ . '/migrate-billing.php';
// db_has_column / db_has_table 的真实实现位于 source-cache.php（本文件兜底包装引用的
// \common\router\ 命名空间已不存在）：先加载真实定义，避免包装触发时调用未定义函数
require_once __DIR__ . '/source-cache.php';
require_once __DIR__ . '/migrate-columns.php';
require_once __DIR__ . '/migrate-settings.php';
require_once __DIR__ . '/migrate-model-meta.php';
require_once __DIR__ . '/migrate-payload.php';
require_once __DIR__ . '/migrate-catalog.php';
require_once __DIR__ . '/migrate-levels.php';
require_once __DIR__ . '/migrate-relay.php';
require_once __DIR__ . '/migrate-model-identity.php';

// db_has_column 和 db_has_table 已移至 common/router.php 避免重复声明

/** @see \common\router\db_has_column() */
if (!function_exists('db_has_column')) {
    function db_has_column(string $table, string $column): bool
    {
        return \common\router\db_has_column($table, $column);
    }
}

/** @see \common\router\db_has_table() */
if (!function_exists('db_has_table')) {
    function db_has_table(string $table): bool
    {
        return \common\router\db_has_table($table);
    }
}

/** 迁移版本号：新增迁移步骤时 +1，同时确保旧版本标记文件失效（重新执行迁移后自动覆盖） */
define('DB_MIGRATION_VERSION', '42');

/** 执行迁移（重复调用安全）；首次完成后写入版本标记，后续请求直接跳过全部检测 */
function migrate_db(): void
{
    // 版本化标记文件存在且版本一致 → 全部迁移已完成，跳过 information_schema/DDL 检测
    // （这些检测在 v1 接口每次请求都会触发，实测约 50-80ms/请求）
    $flagFile = dirname(__DIR__) . '/install/.migrated';
    if (is_file($flagFile) && trim((string)@file_get_contents($flagFile)) === DB_MIGRATION_VERSION) {
        return;
    }
    migrate_tables();
    migrate_levels();
    migrate_key_security();
    migrate_source_keys();
    migrate_columns();
    migrate_source_cooldown();
    migrate_misc();
    migrate_billing();
    // 全部迁移检查通过 → 写入版本标记，后续请求跳过检测
    @file_put_contents($flagFile, DB_MIGRATION_VERSION);
}

/** 步骤16-33：按域拆分执行（settings → 模型元数据 → 载荷/凭据 → 模型目录与索引），顺序与拆分前一致 */
function migrate_misc(): void
{
    migrate_settings();
    migrate_model_meta();
    migrate_payload();
    migrate_catalog();
    migrate_key_tiers();
    migrate_relay_state();
    migrate_model_identity();
}
