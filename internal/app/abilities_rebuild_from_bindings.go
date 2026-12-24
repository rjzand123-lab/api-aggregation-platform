// 由 model_alias_bindings 重建 abilities 索引（status=1 绑定 join status=1 渠道）。
package app

import (
	"errors"

	"aiapigo/internal/mydb"
)

// RebuildAbilitiesFromBindings 由绑定表全量重建 abilities：先删后插（事务内），
// weight 写 0（该列已不参与调度），priority 取绑定 priority（<=0 时用 100）。
// 返回写入的行数；表不存在或 DB 不可用返回 (0, err)。
func (a *App) RebuildAbilitiesFromBindings() (int, error) {
	if a == nil || a.DB == nil {
		return 0, errors.New("数据库不可用")
	}
	// 绑定范围与解析口径一致：渠道专属（channel_id 命中）或供应商范围（channel_id IS NULL 且 provider_id 命中）。
	rows, err := a.DB.Query(
		"SELECT b.public_model AS model_name, s.id AS channel_id, b.priority FROM " + tableModelAliasBindings +
			" b JOIN " + tableAPISources + " s ON s.status = 1 AND (s.id = b.channel_id" +
			" OR (b.channel_id IS NULL AND b.provider_id IS NOT NULL AND s.provider_id = b.provider_id))" +
			" WHERE b.status = 1 ORDER BY s.id ASC, b.priority ASC")
	if err != nil {
		return 0, err
	}
	// 同一 (model_name, channel_id) 可能由多条绑定产生，按最小 priority 去重。
	type key struct {
		model string
		ch    int
	}
	seen := make(map[key]int, len(rows))
	order := make([]key, 0, len(rows))
	for _, r := range rows {
		k := key{model: strOf(r, "model_name"), ch: intOf(r, "channel_id")}
		if k.model == "" || k.ch <= 0 {
			continue
		}
		prio := intOf(r, "priority")
		if prio <= 0 {
			prio = 100
		}
		if prev, ok := seen[k]; ok {
			if prio < prev {
				seen[k] = prio
			}
			continue
		}
		seen[k] = prio
		order = append(order, k)
	}
	err = a.DB.Tx(func(tx *mydb.Tx) error {
		if _, _, err := tx.Exec("DELETE FROM " + tableAbilities); err != nil {
			return err
		}
		for _, k := range order {
			if _, _, err := tx.Exec(
				"INSERT INTO "+tableAbilities+
					" (model_name, channel_id, enabled, priority, weight) VALUES (?, ?, 1, ?, 0)"+
					" ON DUPLICATE KEY UPDATE priority = VALUES(priority), enabled = 1, weight = 0",
				k.model, k.ch, seen[k]); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	a.AbilitiesClearCache()
	return len(order), nil
}
