// WorkBuddy 一键续期：对指定源的所有启用账号逐个用 refreshToken 换新 token。
//
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"log"
	"sync"
)

// RefreshAllWorkBuddy 对指定 WorkBuddy 源的所有启用账号执行一次续期
//
// 返回 (data, true)；源不存在返回 (nil, false)。
// 非 WorkBuddy 源返回 {error: ...}，由 handler 转成 400。
func (a *App) RefreshAllWorkBuddy(sourceID int) (map[string]any, bool) {
	if a == nil || a.DB == nil || sourceID <= 0 {
		return nil, false
	}
	src := a.SourceByID(sourceID)
	if src == nil {
		return nil, false
	}
	if strOf(src, "protocol") != "workbuddy" {
		return map[string]any{"error": "仅支持 WorkBuddy 渠道"}, true
	}
	return a.refreshAllSourceAccounts(sourceID, src, a.refreshOneWorkBuddy), true
}

// refreshAllSourceAccounts 全量续期的公共骨架：并发 3 跑单账号续期并汇总
//
// 2026-12-19 审查修复：WorkBuddy 与 Trae 两处全量续期骨架逐行相同，
// 统一到这里，各渠道只提供单账号续期回调。
func (a *App) refreshAllSourceAccounts(sourceID int, src map[string]any, one func(map[string]any) map[string]any) map[string]any {
	keys := a.SourceKeysEnabled(sourceID)
	if len(keys) == 0 {
		return map[string]any{"error": "该渠道没有启用中的账号"}
	}
	items := make([]map[string]any, len(keys))
	sem := make(chan struct{}, 3)
	var wg sync.WaitGroup
	for i, sk := range keys {
		wg.Add(1)
		go func(i int, sk map[string]any) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			items[i] = one(sk)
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
	}
}

// refreshOneWorkBuddy 单账号续期；返回值不含任何 token / 明文
func (a *App) refreshOneWorkBuddy(sk map[string]any) map[string]any {
	id := intOf(sk, "id")
	item := map[string]any{
		"id":                id,
		"note":              strOf(sk, "note"),
		"ok":                false,
		"has_refresh":       false,
		"old_expires_at_ms": int64(0),
		"new_expires_at_ms": int64(0),
		"error":             "",
	}

	// 解密只在本函数内存中进行，立刻交给 WorkBuddyRefresh，不落任何输出。
	plain := a.SourceKeyPlain(sk)
	cred := WorkBuddyParseCredential(plain)
	if cred == nil {
		item["error"] = "凭据无法解析"
		return item
	}
	item["has_refresh"] = cred.RefreshToken != ""
	item["old_expires_at_ms"] = cred.ExpiresAtMs
	if cred.RefreshToken == "" {
		item["error"] = "没有 refreshToken，无法自动续期"
		return item
	}

	fresh := a.WorkBuddyRefresh(cred, id)
	// WorkBuddyRefresh 在抢不到并发锁/刷新失败时返回原指针；
	// 成功时返回新指针。用指针判断，避免把“没刷新”误报成成功。
	if fresh == nil || fresh == cred || fresh.AccessToken == "" {
		item["error"] = "刷新失败（refreshToken 可能已过期或被撤销）"
		if a.Redis != nil {
			a.Redis.SetEX("wb:refresh:denied:"+Itoa(id), 24*3600, "1")
		}
		log.Printf("WorkBuddy 续期: 账号%d 失败", id)
		return item
	}

	if a.Redis != nil {
		a.Redis.Del("wb:refresh:denied:" + Itoa(id))
	}
	item["ok"] = true
	item["new_expires_at_ms"] = fresh.ExpiresAtMs
	log.Printf("WorkBuddy 续期: 账号%d 成功", id)
	return item
}
