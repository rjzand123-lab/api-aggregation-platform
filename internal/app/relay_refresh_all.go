// WorkBuddy 一键续期：对指定源的所有启用账号逐个用 refreshToken 换新 token。
//
// 安全边界（用户明确要求）：
//   - 凭据只在内存中解密后传给 WorkBuddyRefresh；
//   - 本文件不返回、不打印、不记录 accessToken / refreshToken / key_value；
//   - 接口只返回账号 id/备注、成功失败、过期时间戳、固定错误文案；
//   - 日志只记账号 id 与成功/失败，不记任何凭据内容。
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
	keys := a.SourceKeysEnabled(sourceID)
	if len(keys) == 0 {
		return map[string]any{"error": "该渠道没有启用中的账号"}, true
	}

	items := make([]map[string]any, len(keys))
	// 并发 3：11 个账号串行最坏 11×15s，管理端请求可能超时；
	// 并发太高又容易触发上游风控，3 是本项目探测类请求的常用折中。
	sem := make(chan struct{}, 3)
	var wg sync.WaitGroup
	for i, sk := range keys {
		wg.Add(1)
		go func(i int, sk map[string]any) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			items[i] = a.refreshOneWorkBuddy(sk)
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
