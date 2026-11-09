<?php
/**
 * 数据库迁移步骤 31、33：模型目录/别名表 + abilities 物化索引（建表后回填）
 * 由 common/migrate.php 的 migrate_misc() 调度；幂等，可重复执行。
 */
declare(strict_types=1);

/** 步骤31、33：model_catalog / model_aliases / abilities 建表与回填 */
function migrate_catalog(): void
{
    // 31. 模型目录：model_catalog（全局一等对象，一行一个裸模型名）+ model_aliases（旧对外 ID 兼容层）。
    //     为什么建表：对外模型 ID 目前由 api_sources.models 逐源拼出——同名模型跨源重复、档位前缀
    //     随命名模式（english/english2/chinese/family）变化，模型本身无法单独维护状态/标签/排序。
    //     目录表把「模型」提升为一等对象；别名表让旧 ID（free/xxx、免费/xxx、族前缀/xxx）继续可解析。
    //     capabilities 用 TEXT 存 JSON 而非 JSON 列：宝塔环境 MySQL 版本不确定，TEXT 兼容性更稳。
    if (!db_has_table('model_catalog')) {
        db()->prepare("CREATE TABLE IF NOT EXISTS model_catalog (
  id INT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
  model_name VARCHAR(191) NOT NULL COMMENT '对外模型ID（唯一，不带档位前缀）',
  upstream_name VARCHAR(191) NOT NULL DEFAULT '' COMMENT '默认上游模型名，空=同model_name',
  vendor VARCHAR(64) NOT NULL DEFAULT '',
  context_len INT UNSIGNED NOT NULL DEFAULT 0,
  capabilities TEXT NULL COMMENT 'JSON: {\"vision\":true,...}',
  tags VARCHAR(255) NOT NULL DEFAULT '',
  status TINYINT NOT NULL DEFAULT 1 COMMENT '1=对用户可见 0=隐藏',
  coding_ref SMALLINT NOT NULL DEFAULT 0,
  coding_manual TINYINT NOT NULL DEFAULT 0,
  is_free TINYINT NOT NULL DEFAULT 0,
  sort INT NOT NULL DEFAULT 100,
  created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  UNIQUE KEY uk_model_name (model_name),
  KEY idx_status (status)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='模型目录（全局一等对象）'")->execute();
    }
    if (!db_has_table('model_aliases')) {
        db()->prepare("CREATE TABLE IF NOT EXISTS model_aliases (
  alias VARCHAR(191) NOT NULL PRIMARY KEY COMMENT '旧对外ID，如 free/gpt-4o',
  model_name VARCHAR(191) NOT NULL,
  KEY idx_model (model_name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='模型ID别名（兼容层）'")->execute();
    }
    // 建表后立即回填一次（require 放本步内 + function_exists 保护，避免加载顺序/重复声明问题）。
    // 回填失败只记日志不阻断迁移：目录为空时后台仍能正常用，下次部署/重跑迁移会再尝试。
    require_once __DIR__ . '/model-catalog.php';
    if (function_exists('model_catalog_backfill')) {
        try {
            model_catalog_backfill();
        } catch (\Throwable $e) {
            error_log('migrate 31 模型目录回填失败：' . $e->getMessage());
        }
    }
    // 33. abilities 物化索引（模型×渠道可用索引）：路由选源从「每次线性扫描 api_sources.models JSON」
    //     改为查本表；表可随时从 api_sources 全量重建（abilities_rebuild）。
    //     enabled 暂只按源启用计算，model_catalog.status（模型隐藏）留待后续步骤。
    if (!db_has_table('abilities')) {
        db()->prepare("CREATE TABLE IF NOT EXISTS abilities (
  model_name VARCHAR(191) NOT NULL,
  channel_id INT UNSIGNED NOT NULL,
  enabled TINYINT NOT NULL DEFAULT 1,
  priority INT NOT NULL DEFAULT 100,
  weight INT NOT NULL DEFAULT 0,
  updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (model_name, channel_id),
  KEY idx_lookup (model_name, enabled, priority)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='模型×渠道可用索引（路由用，可从 api_sources 全量重建）'")->execute();
    }
    // 建表后立即回填一次；失败只记日志不阻断迁移，后续管理端写操作会再次触发重建。
    require_once __DIR__ . '/abilities.php';
    if (function_exists('abilities_rebuild')) {
        try {
            abilities_rebuild();
        } catch (\Throwable $e) {
            error_log('migrate 33 abilities 回填失败：' . $e->getMessage());
        }
    }
}
