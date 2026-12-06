// 分项扣减测试的库准备（2026-12-06）。
//
// ## 为什么测试要自己建列
//
// 分项六列由 app 包的迁移在**服务启动时**执行（migrate_grant_parts.go）。
// 本包测试跑在开发机上，库里的列可能还没加上，于是所有分项用例都会
// 死在 "Unknown column 'token_limit_hit'" 上——测的不是代码而是「迁移跑过没有」。
//
// 这里按迁移同样的幂等语义补齐列（先查 information_schema 再 ADD），
// 让测试不依赖「服务已经重启过一次」这个外部状态。
//
// 权限不足时**跳过**而不是失败：DDL 权限是环境属性，
// 让它变成测试红灯会掩盖真正的逻辑回归。
package usergrant

import "testing"

// partsColumns 分项六列的 DDL（与 app/migrate_grant_parts.go 逐字同义）
var partsColumns = [][2]string{
	{"token_limit_hit", "bigint(20) NOT NULL DEFAULT '0'"},
	{"token_limit_miss", "bigint(20) NOT NULL DEFAULT '0'"},
	{"token_limit_out", "bigint(20) NOT NULL DEFAULT '0'"},
	{"token_used_hit", "bigint(20) NOT NULL DEFAULT '0'"},
	{"token_used_miss", "bigint(20) NOT NULL DEFAULT '0'"},
	{"token_used_out", "bigint(20) NOT NULL DEFAULT '0'"},
}

// ensurePartsColumns 确保分项六列存在（幂等；无权限则跳过整个测试）
func ensurePartsColumns(t *testing.T, s *Store) {
	t.Helper()
	for _, c := range partsColumns {
		row, err := s.DB.QueryRow(
			`SELECT COUNT(*) AS n FROM information_schema.COLUMNS
			 WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'user_extra_grant_batches'
			   AND COLUMN_NAME = ?`, c[0])
		if err != nil {
			t.Skipf("查不到列信息，跳过：%v", err)
		}
		if asInt64(row["n"]) > 0 {
			continue
		}
		if _, _, err := s.DB.Exec(
			"ALTER TABLE user_extra_grant_batches ADD COLUMN " + c[0] + " " + c[1]); err != nil {
			t.Skipf("没有 DDL 权限补列 %s，跳过：%v", c[0], err)
		}
	}
}
