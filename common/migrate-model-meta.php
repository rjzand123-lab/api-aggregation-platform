<?php
/**
 * 数据库迁移步骤 24-27、35：模型级标签表 / 编程参考列 / 倍率 / 密钥用途与命名模式
 * 由 common/migrate.php 的 migrate_misc() 调度；幂等，可重复执行。
 */
declare(strict_types=1);

/** 步骤24-27、35：model_meta 表与编程参考、倍率列，client_keys.prefer，命名模式设置 */
function migrate_model_meta(): void
{
    // 24. model_meta 表（模型级标签：速度/免费/多模态/编程/聊天，源+模型 唯一）
    if (!db_has_table('model_meta')) {
        $sql = "CREATE TABLE IF NOT EXISTS model_meta (
            id INT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
            source_id INT UNSIGNED NOT NULL COMMENT 'api_sources.id',
            model_id VARCHAR(191) NOT NULL COMMENT '模型ID（源内名称）',
            speed_ms INT NOT NULL DEFAULT 0 COMMENT '实测最快延迟(毫秒)，0=未测',
            is_free TINYINT NOT NULL DEFAULT 0 COMMENT '免费:0=付费 1=免费',
            vision TINYINT NOT NULL DEFAULT 0 COMMENT '多模态(图片):0=否 1=是',
            coding TINYINT NOT NULL DEFAULT 0 COMMENT '编程能力强:0=否 1=是',
            chat TINYINT NOT NULL DEFAULT 1 COMMENT '适合聊天:0=否 1=是',
            speed_at DATETIME NULL COMMENT '最近一次测速时间',
            updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
            UNIQUE KEY uk_source_model (source_id, model_id)
        ) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='模型级标签(速度/免费/能力)，/v1/models 展示与路由排序用'";
        db()->prepare($sql)->execute();
    }
    // 25. model_meta 编程能力参考列：自动标注信号 + 权威基准分数（公开数据，来源可审计）
    if (!db_has_column('model_meta', 'coding_ref')) {
        db()->prepare("ALTER TABLE model_meta ADD COLUMN
            coding_ref VARCHAR(32) NOT NULL DEFAULT '' COMMENT '编程参考分（如 SWE-bench Verified %），公开基准数据' AFTER coding")->execute();
    }
    if (!db_has_column('model_meta', 'coding_ref_note')) {
        db()->prepare("ALTER TABLE model_meta ADD COLUMN
            coding_ref_note VARCHAR(191) NOT NULL DEFAULT '' COMMENT '参考分来源标注（厂商报告/榜单名+日期）' AFTER coding_ref")->execute();
    }
    if (!db_has_column('model_meta', 'coding_ref_at')) {
        db()->prepare("ALTER TABLE model_meta ADD COLUMN
            coding_ref_at DATETIME NULL COMMENT '参考分数据采集/更新时间' AFTER coding_ref_note")->execute();
    }
    // 26. 编程参考分数值化：coding_ref 从分档字符串改 0-100 数值（公开信号打分/人工权威分），
    //     加 coding_manual 人工覆盖标记；client_keys.prefer 密钥用途（chat/coding 排序用）
    $codingRefType = db()->query("SHOW COLUMNS FROM model_meta LIKE 'coding_ref'")->fetch();
    if ($codingRefType && stripos((string)$codingRefType['Type'], 'varchar') !== false) {
        // 旧分档数据转换：S=85 A=70 B=55（旧脚本标的值）；其余（含空串）→ 0，再改列类型
        db()->prepare("UPDATE model_meta SET coding_ref = CASE coding_ref WHEN 'S' THEN 85 WHEN 'A' THEN 70 WHEN 'B' THEN 55 ELSE 0 END")->execute();
        db()->prepare("ALTER TABLE model_meta MODIFY coding_ref SMALLINT NOT NULL DEFAULT 0 COMMENT '编程参考分0-100：公开信号打分或人工权威分，0=未标注'")->execute();
    }
    if (!db_has_column('model_meta', 'coding_manual')) {
        db()->prepare("ALTER TABLE model_meta ADD COLUMN
            coding_manual TINYINT NOT NULL DEFAULT 0 COMMENT '人工覆盖标记:1=人工填写过参考分（脚本不再覆盖）' AFTER coding_ref_at")->execute();
    }
    // 35. 反代积分倍率（源×模型维度）：WorkBuddy/Qoder 目录已解析出 multiplier，
    //     落 model_meta 才能保存后不丢；NULL=上游未提供，数值越低越便宜。
    if (!db_has_column('model_meta', 'multiplier')) {
        db()->prepare("ALTER TABLE model_meta ADD COLUMN
            multiplier DECIMAL(10,4) NULL COMMENT '反代积分倍率（越低越便宜；NULL=上游未提供）' AFTER coding_manual")->execute();
    }
    if (!db_has_column('client_keys', 'prefer')) {
        db()->prepare("ALTER TABLE client_keys ADD COLUMN
            prefer VARCHAR(16) NOT NULL DEFAULT 'chat' COMMENT '密钥用途:chat=聊天(默认排序) coding=编程倾向(模型按参考分降序)' AFTER rep_detect")->execute();
    }
    // 编程勾选阈值设置（settings 表，默认 65）
    $thr = db()->prepare('SELECT svalue FROM settings WHERE skey = ?');
    $thr->execute(['coding_ref_threshold']);
    if (!$thr->fetchColumn()) {
        db()->prepare('INSERT INTO settings (skey, svalue) VALUES (?, ?) ON DUPLICATE KEY UPDATE skey = skey')
           ->execute(['coding_ref_threshold', '65']);
    }
    // 27. 模型命名模式（settings.naming_mode：english/english2/chinese/family，默认 english）
    $nm = db()->prepare('SELECT svalue FROM settings WHERE skey = ?');
    $nm->execute(['naming_mode']);
    if (!$nm->fetchColumn()) {
        db()->prepare('INSERT INTO settings (skey, svalue) VALUES (?, ?) ON DUPLICATE KEY UPDATE skey = skey')
           ->execute(['naming_mode', 'english']);
    }
}
