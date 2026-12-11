// Trae 一键续期 / 补全身份：对指定源的所有启用账号逐个续期并补昵称。
//
// 与 relay_refresh_all.go（WorkBuddy）同一套安全边界：
//   - 凭据只在内存中解密后使用；
//   - 本文件不返回、不打印、不记录 token / refreshToken / key_value；
//   - 接口只返回账号 id/备注/昵称、成功失败、过期时间戳、固定错误文案。
//
// 为什么把「补昵称」并进续期而不是单开一个按钮：两者都要为每个账号解一次
// 凭据并发一次上游请求，分成两个按钮等于把同一批账号打两遍（有风控成本）。
// 续期成功时顺手把 userId / username 补上，一个动作解决两件事。
package app

import (
	"encoding/json"
	"log"
	"strings"
	"sync"
)

// RefreshAllTrae 对指定 Trae 源的所有启用账号执行一次续期 + 身份补全
//
// 返回 (data, true)；源不存在返回 (nil, false)。
func (a *App) RefreshAllTrae(sourceID int) (map[string]any, bool) {
	if a == nil || a.DB == nil || sourceID <= 0 {
		return nil, false
	}
	src := a.SourceByID(sourceID)
	if src == nil {
		return nil, false
	}
	keys := a.SourceKeysEnabled(sourceID)
	if len(keys) == 0 {
		return map[string]any{"error": "该渠道没有启用中的账号"}, true
	}

	items := make([]map[string]any, len(keys))
	// 并发 3：与 WorkBuddy 同一折中（串行会超时，太高会触发上游风控）
	sem := make(chan struct{}, 3)
	var wg sync.WaitGroup
	for i, sk := range keys {
		wg.Add(1)
		go func(i int, sk map[string]any) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			items[i] = a.refreshOneTrae(sk)
		}(i, sk)
	}
	wg.Wait()

	okN := 0
	for _, it := range items {
		if it["ok"] == true {
			okN++
		}
	}
	return map[string]any{
		"source_id":    sourceID,
		"name":         strOf(src, "name"),
		"total":        len(items),
		"ok_count":     okN,
		"failed_count": len(items) - okN,
		"items":        items,
	}, true
}

// refreshOneTrae 单账号续期 + 补身份；返回值不含任何 token / 明文
func (a *App) refreshOneTrae(sk map[string]any) map[string]any {
	id := intOf(sk, "id")
	item := map[string]any{
		"id":                id,
		"note":              strOf(sk, "note"),
		"ok":                false,
		"has_refresh":       false,
		"old_expires_at_ms": int64(0),
		"new_expires_at_ms": int64(0),
		"username":          "",
		"error":             "",
	}

	plain := a.SourceKeyPlain(sk)
	cred := TraeParseCredential(plain)
	if cred == nil {
		item["error"] = "凭据无法解析"
		return item
	}
	item["has_refresh"] = strings.TrimSpace(strOf(cred, "refreshToken")) != ""
	item["old_expires_at_ms"] = traeExpiresAtMs(cred)
	if !item["has_refresh"].(bool) {
		// 没有 refreshToken 不代表这个账号不能用：可能还没过期。
		// 只补身份，不报「失败」——那是误导。
		if a.TraeFillIdentity(cred) {
			a.persistTraeCredential(id, cred)
		}
		item["ok"] = true
		item["username"] = strings.TrimSpace(strOf(cred, "username"))
		item["new_expires_at_ms"] = traeExpiresAtMs(cred)
		item["error"] = "没有 refreshToken，仅补全身份（过期后需重新登录）"
		return item
	}

	fresh, msg := a.TraeExchangeToken(cred)
	if fresh == nil {
		item["error"] = "续期失败：" + msg
		log.Printf("Trae 续期: 账号%d 失败", id)
		return item
	}
	a.TraeFillIdentity(fresh)
	if !a.persistTraeCredential(id, fresh) {
		item["error"] = "续期成功但回写失败（加密不可用或写库错误）"
		return item
	}
	item["ok"] = true
	item["new_expires_at_ms"] = traeExpiresAtMs(fresh)
	item["username"] = strings.TrimSpace(strOf(fresh, "username"))
	log.Printf("Trae 续期: 账号%d 成功", id)
	return item
}

// persistTraeCredential 加密回写一条 Trae 凭据并清缓存
//
// 回写失败必须让调用方知道：静默失败会表现为「界面上续期成功、实际仍在用
// 旧 token」，下次请求又撞 401，排查时完全看不出发生了什么。
func (a *App) persistTraeCredential(sourceKeyID int, cred map[string]any) bool {
	if sourceKeyID <= 0 || cred == nil {
		return false
	}
	raw, err := json.Marshal(cred)
	if err != nil {
		return false
	}
	enc, eerr := a.KeyEncrypt(string(raw))
	if eerr != nil {
		return false
	}
	if _, _, uerr := a.DB.Exec("UPDATE source_keys SET key_value = ? WHERE id = ?", enc, sourceKeyID); uerr != nil {
		return false
	}
	if row, qerr := a.DB.QueryRow("SELECT source_id FROM source_keys WHERE id = ?", sourceKeyID); qerr == nil && row != nil {
		if sid := intOf(row, "source_id"); sid > 0 {
			a.invalidateSourceKeys(sid)
		}
	}
	return true
}
