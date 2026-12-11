// 本文件由 sourcemanage.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"strings"
)

// saveSourceKeys 保存源的密钥列表（明文必须加密后落库）
func (a *App) saveSourceKeys(sourceID int, keys []SourceKeyInput) error {
	if len(keys) == 0 {
		return nil
	}
	// 现有密钥 id 集合（用于区分更新/新增）
	existing := map[int]bool{}
	rows, _ := a.DB.Query("SELECT id FROM source_keys WHERE source_id = ?", sourceID)
	for _, r := range rows {
		existing[intOf(r, "id")] = true
	}
	keep := map[int]bool{}
	for _, k := range keys {
		note := truncateUTF8(strings.TrimSpace(k.Note), 100)
		val := strings.TrimSpace(k.Value)
		if val == "" {
			continue
		}
		// fail-closed：加密不可用就报错，绝不落明文
		enc, err := a.KeyEncrypt(val)
		if err != nil {
			return err
		}
		if k.ID > 0 && existing[k.ID] {
			if k.SharedSet {
				a.DB.Exec("UPDATE source_keys SET note=?, key_value=?, enabled=?, shared=? WHERE id=? AND source_id=?",
					note, enc, k.Enabled, clampShared(k.Shared), k.ID, sourceID)
			} else {
				// 没提交 shared 就保持原值：用户端弹窗没有这个控件，
				// 无条件写 0 会把管理员标好的共享号静默清零。
				a.DB.Exec("UPDATE source_keys SET note=?, key_value=?, enabled=? WHERE id=? AND source_id=?",
					note, enc, k.Enabled, k.ID, sourceID)
			}
			keep[k.ID] = true
			continue
		}
		_, lastID, err := a.DB.Exec(
			"INSERT INTO source_keys (source_id, note, key_value, enabled, shared) VALUES (?,?,?,?,?)",
			sourceID, note, enc, k.Enabled, clampShared(k.Shared))
		if err != nil {
			return err
		}
		keep[int(lastID)] = true
	}
	// 删除不再提交的密钥（保留历史 rem 语义：未提交即删除，与 PHP 一致）
	for id := range existing {
		if !keep[id] {
			a.DB.Exec("DELETE FROM source_keys WHERE id = ? AND source_id = ?", id, sourceID)
		}
	}
	a.CacheClear("sources")
	return nil
}

// clampShared 共享号标记归一成 0/1（tinyint 不接受其它数字）
//
// 非 0 一律按 1：管理员勾了就是「优先烧掉」，把 2 或 -1 当 0 处理会让
// 他勾了却看不出为什么没生效。
func clampShared(v int) int {
	if v != 0 {
		return 1
	}
	return 0
}

// ToggleUserSource 启停用户自有源
func (a *App) ToggleUserSource(sourceID, userID, status int) string {
	row, err := a.DB.QueryRow("SELECT id FROM api_sources WHERE id = ? AND user_id = ?", sourceID, userID)
	if err != nil || row == nil {
		return "源不存在或无权修改"
	}
	a.DB.Exec("UPDATE api_sources SET status = ? WHERE id = ? AND user_id = ?", status, sourceID, userID)
	a.CacheClear("sources")
	return ""
}

// DeleteUserSource 删除用户自有源（连带密钥）
func (a *App) DeleteUserSource(sourceID, userID int) string {
	row, err := a.DB.QueryRow("SELECT id FROM api_sources WHERE id = ? AND user_id = ?", sourceID, userID)
	if err != nil || row == nil {
		return "源不存在或无权删除"
	}
	a.DB.Exec("DELETE FROM source_keys WHERE source_id = ?", sourceID)
	a.DB.Exec("DELETE FROM api_sources WHERE id = ? AND user_id = ?", sourceID, userID)
	a.CacheClear("sources")
	return ""
}

// ParseRateLimitCodes 解析并校验限流状态码列表
func ParseRateLimitCodes(raw string) ([]string, bool) {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	seen := map[int]bool{}
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		n, ok := toIntStrict(p)
		if !ok || n < 400 || n > 599 {
			return nil, false
		}
		if seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, Itoa(n))
	}
	return out, true
}
