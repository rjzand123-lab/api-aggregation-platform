// abilities.weight 死字段的收尾（2026-11-30 清理）
//
// ## 背景
//
// abilities 表有 weight 列，历史上被 SELECT 出来、放进 map、还进了 Redis 缓存，
// 但**没有任何排序或选择逻辑读它**：
//
//	SelectorAbilityIDs → 只取 channel_id / enabled
//	SourceCandidatesSort → 用 isFree*1e6 + minSpeedMs，再 priority
//	前端 → 搜遍 static/js，只有 CSS 的 font-weight，没有 weight 输入框
//
// 生产实测：30 行 abilities 的 weight 全部是 0，写入侧也恒写 0。
//
// ## 本次处理
//
// ① 查询侧不再 SELECT weight（abilities.go）
// ② 写入侧不再 INSERT weight（abilities.go）
// ③ 保留数据库列（存量库已有该列，删列是破坏性 DDL，不在本次范围）
// ④ 新增本文件的巡检函数，用于发现「有人手工把 weight 配成非 0」的情况
//
// ## 为什么保留列而不删
//
// - 存量生产库已有该列，DROP COLUMN 不可逆，且需停机窗口
// - 保留它对功能零影响（无人读）
// - 将来若要重新引入加权调度，该列可直接复用
//
// 若确认永不使用，可在后续版本用
//
//	ALTER TABLE abilities DROP COLUMN weight
//
// 清理（需单独评估，不在本次范围）。
package app

import "log"

// AbilitiesWeightMisconfig 检查是否有源把 weight 配成了非 0
//
// 返回非 0 的 (model_name, channel_id, weight) 列表。
//
// 用途：weight 已不参与调度。若运营手工把它改成非 0（以为能调权重），
// 这里能报出来，避免「配置了却不生效」静默失败。
//
// 建议在「重建 abilities 索引」后调用并记日志。
func (a *App) AbilitiesWeightMisconfig() []map[string]any {
	if a.DB == nil {
		return nil
	}
	rows, err := a.DB.Query(
		`SELECT model_name, channel_id, weight FROM abilities
		 WHERE weight <> 0 ORDER BY weight DESC LIMIT 50`)
	if err != nil {
		return nil
	}
	if len(rows) == 0 {
		return nil
	}
	log.Printf("abilities.weight 已不参与调度，但发现 %d 行非 0 配置（不会生效，建议清零）：%v",
		len(rows), rows[:minInt(len(rows), 5)])
	return rows
}
