// 上游密钥/反代账号的启停：把某一把密钥「当作不存在」，但不删除数据。
//
// ## 为什么需要独立接口
//
// source_keys.enabled 字段一直存在，且选源逻辑早就按它过滤
//（见 sources_part2.go 的 SourceKeysEnabled：`WHERE enabled = 1`）。
// 缺的只是**管理入口**——此前只能改库。
//
// 注意与 client_keys 的 key_toggle 区分：那个管的是「用户拿来调我们接口的
// 客户端密钥」，本文件管的是「我们拿去打上游的上游密钥」。两者完全不同层，
// 混用会让管理员禁错了对象。
//
// ## 语义：禁用 = 相当于不存在（但数据保留）
//
//	· 不参与选源、不参与轮换、不参与探测
//	· 历史统计（request_count / success_count）全部保留
//	· 可随时重新启用，启用后立即恢复参与
//
// ## 缓存必须同步失效
//
// 密钥列表有两层缓存：Redis（source_keys:<sid>，30s）+ 进程内 L1（10s）。
// 禁用后不主动清缓存的话，最长 30 秒内请求**仍会打到它**——
// 那就不是「相当于不存在」了。所以每次启停都必须清掉这两层。
package app

import "log"

// SetSourceKeyEnabled 启用/禁用某把上游密钥
//
// 返回受影响行数（0 表示该密钥不存在或状态本来就是目标值）。
// 调用方据此判断是否真的发生了变更。
func (a *App) SetSourceKeyEnabled(keyID int, enabled bool) (int, error) {
	if keyID <= 0 {
		return 0, nil
	}
	// 先查 source_id：缓存是按源清理的，不知道源就没法失效
	row, err := a.DB.QueryRow(
		`SELECT source_id FROM source_keys WHERE id = ? LIMIT 1`, keyID)
	if err != nil || row == nil {
		return 0, err
	}
	sourceID := intOf(row, "source_id")
	if sourceID <= 0 {
		return 0, nil
	}
	v := 0
	if enabled {
		v = 1
	}
	affected, _, err := a.DB.Exec(
		`UPDATE source_keys SET enabled = ? WHERE id = ?`, v, keyID)
	if err != nil {
		return 0, err
	}
	if affected > 0 {
		a.invalidateSourceKeysCache(sourceID)
	}
	return int(affected), nil
}

// SetSourceKeysEnabledBySource 批量启停某源下的全部密钥
//
// 用途：整个反代渠道一键停用/恢复。返回受影响行数。
func (a *App) SetSourceKeysEnabledBySource(sourceID int, enabled bool) (int, error) {
	if sourceID <= 0 {
		return 0, nil
	}
	v := 0
	if enabled {
		v = 1
	}
	affected, _, err := a.DB.Exec(
		`UPDATE source_keys SET enabled = ? WHERE source_id = ? AND enabled <> ?`,
		v, sourceID, v)
	if err != nil {
		return 0, err
	}
	if affected > 0 {
		a.invalidateSourceKeysCache(sourceID)
	}
	return int(affected), nil
}

// nullableTimeStr 可空时间列转字符串（NULL 保持 nil，前端显示「—」）
func nullableTimeStr(m map[string]any, k string) any {
	v := m[k]
	if v == nil {
		return nil
	}
	if s, ok := v.(string); ok {
		return s
	}
	return nil
}

// invalidateSourceKeysCache 清掉某源密钥列表的两层缓存
//
// 必须同时清 Redis 与 L1：只清一层的话另一层还会把旧数据喂回来，
// 禁用最长 30 秒不生效（见文件头注释）。
func (a *App) invalidateSourceKeysCache(sourceID int) {
	if sourceID <= 0 {
		return
	}
	if _, err := a.Redis.Del("source_keys:" + Itoa(sourceID)); err != nil {
		// 清缓存失败不能阻断启停本身：数据已落库，最坏是等 TTL 自然过期。
		// 但要记日志，否则「点了禁用还有请求打过去」会变成查不出的悬案。
		log.Printf("源%d 密钥缓存清理失败（数据已落库，将等 TTL 过期）: %v", sourceID, err)
	}
	a.l1.del("sk:" + Itoa(sourceID))
}

// SourceKeyRows 列出某源的全部密钥（含禁用的），供管理端展示
//
// 与 SourceKeysEnabled 的区别：那个只回启用中的（选源用），
// 这个回全部（管理端要能看到并重新启用被禁用的）。
//
// **绝不返回 key_value 明文**：管理端只需要知道「有哪些密钥、状态如何」，
// 展示明文会把凭据暴露在前端与网络里（见 security 技能的错误收敛原则）。
func (a *App) SourceKeyRows(sourceID int) []map[string]any {
	if sourceID <= 0 || a.DB == nil {
		return nil
	}
	rows, err := a.DB.Query(
		`SELECT id, source_id, note, enabled, request_count, success_count, fail_count,
		        consecutive_fail, last_used, created_at, shared
		   FROM source_keys WHERE source_id = ? ORDER BY id ASC`, sourceID)
	if err != nil {
		return nil
	}
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		out = append(out, map[string]any{
			"id":               intOf(r, "id"),
			"source_id":        intOf(r, "source_id"),
			"note":             strOf(r, "note"),
			"enabled":          intOf(r, "enabled"),
			"request_count":    intOf(r, "request_count"),
			"success_count":    intOf(r, "success_count"),
			"fail_count":       intOf(r, "fail_count"),
			"consecutive_fail": intOf(r, "consecutive_fail"),
			// 共享号标记（2026-12-11）：管理员看列表时要能区分「临时号」与「自己的号」
			"shared": intOf(r, "shared") == 1,
			"last_used":        nullableTimeStr(r, "last_used"),
			"created_at":       strOf(r, "created_at"),
		})
	}
	return out
}
