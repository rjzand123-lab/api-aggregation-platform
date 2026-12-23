// 分项扣减测试的库准备（2026-12-06）。
//
// ## 为什么测试要自己建列
//
// 分项六列与输出防护六列都由 app 包的迁移在**服务启动时**执行
// （migrate_grant_parts.go / migrate_grant_pause.go）。本包测试跑在开发机上，
// 库里的列可能还没加上，于是所有用例都会死在
// "Unknown column 'token_limit_hit'" 或 "Unknown column 'pause_state'" 上
// ——测的不是代码而是「迁移跑过没有」。
//
// 这里按迁移同样的幂等语义补齐列（先查 information_schema 再 ADD），
// 让测试不依赖「服务已经重启过一次」这个外部状态。
//
// 权限不足时**跳过**而不是失败：DDL 权限是环境属性，
// 让它变成测试红灯会掩盖真正的逻辑回归。
package usergrant

import "testing"

// partsColumns 分项六列 + 输出防护六列的 DDL（与 app 侧迁移逐字同义）
var partsColumns = [][2]string{
	{"token_limit_hit", "bigint(20) NOT NULL DEFAULT '0'"},
	{"token_limit_miss", "bigint(20) NOT NULL DEFAULT '0'"},
	{"token_limit_out", "bigint(20) NOT NULL DEFAULT '0'"},
	{"token_used_hit", "bigint(20) NOT NULL DEFAULT '0'"},
	{"token_used_miss", "bigint(20) NOT NULL DEFAULT '0'"},
	{"token_used_out", "bigint(20) NOT NULL DEFAULT '0'"},
	// 输出防护（2026-12-07）：扣减语句现在无条件读写这六列，
	// 缺任何一列都会让**所有**扣减路径报 1054，而不是只让防护失效。
	{"pause_state", "tinyint(1) NOT NULL DEFAULT '0'"},
	{"pause_at", "datetime DEFAULT NULL"},
	{"pause_reason", "varchar(200) NOT NULL DEFAULT ''"},
	{"pause_base_out", "bigint(20) NOT NULL DEFAULT '0'"},
	{"suspicious", "tinyint(1) NOT NULL DEFAULT '0'"},
	{"suspicious_at", "datetime DEFAULT NULL"},
	// 峰时已用（2026-12-08）：均衡版包的「峰时最多一半」约束靠它记账。
	// 与上面六列同理——扣减路径会读写它，缺列时测试测的是迁移状态而非逻辑。
	{"token_used_peak", "bigint(20) NOT NULL DEFAULT '0'"},
}

// ensurePartsColumns 确保上述列存在（幂等；无权限则跳过整个测试）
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
