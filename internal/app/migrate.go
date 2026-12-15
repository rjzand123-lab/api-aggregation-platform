// 幂等自动迁移：只做新增表 / 新增列 / 新增索引，从不 DROP/MODIFY/RENAME。
// 单条失败仅告警不阻断启动；成功后写 settings 标记，启动只比对一次版本。
package app

import (
	"hash/fnv"
	"strconv"
)

// migrateMarkKey settings 键：已完成迁移的标记值（版本号 + 清单指纹）
const migrateMarkKey = "schema_migration_version"

// currentSchemaVersion 本代码期望的迁移版本：每新增一条迁移就 +1（单调递增）。
// 2026-12-15 追加：model_meta.max_ok_chars / min_fail_chars（上下文容量自动学习），见 migrate_ctxcap.go。
// 历史迁移记录见 git 历史与知识库；标记值同时含清单指纹（migrationMark），忘记 bump 也能自愈。
const currentSchemaVersion = 2026121501

// migrationMark 迁移标记值 = 版本号 + 迁移清单指纹（2026-12-05 线上事故后加）。
// 指纹覆盖清单内容，忘记 bump 版本号也能自愈；只取表名列名不取 DDL 全文。
func migrationMark(cols []schemaColumn, indexes []schemaIndex, tables []string) string {
	h := fnv.New64a()
	for _, sql := range tables {
		h.Write([]byte(tableNameOfCreate(sql) + "|"))
	}
	for _, c := range cols {
		h.Write([]byte(c.Table + "." + c.Column + "|"))
	}
	for _, i := range indexes {
		h.Write([]byte(i.Table + "." + i.Name + "|"))
	}
	return Itoa(currentSchemaVersion) + ":" + strconv.FormatUint(h.Sum64(), 16)
}

// schemaColumn 一条「确保某列存在」的迁移
type schemaColumn struct {
	Table string
	// Column 列名
	Column string
	// DDL 该列的完整定义（ADD COLUMN 之后的部分）
	DDL string
	// Why 缺该列会影响什么（告警日志里说明用）
	Why string
}

// schemaIndex 一条「确保某索引存在」的迁移
type schemaIndex struct {
	Table  string
	Name   string
	SQL    string // CREATE INDEX ...（不含 IF NOT EXISTS，MySQL 不支持，由代码先查）
	Why    string
	Unique bool
}

// schemaMigrationsCore 核心列清单见 migrate_corecols.go：清单是数据，
// 版本标记 / 指纹 / 执行逻辑留在本文件与 migrate_part3.go，两者分开维护。
// 新增一条迁移后不需要改本文件的结构，但要记得把 currentSchemaVersion +1
// （指纹会兜住忘记 bump 的情况，版本号仍要人读得到进度）。
