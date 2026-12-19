// 源查询与缓存（APCu 5s → Redis 60s → DB）。
//
// 与 PHP 的 common/source-cache.php 对齐。这里是选源的唯一数据入口，
// 所有过滤（权限/模型/限流/冷却）都建立在这份列表之上。
package app

import (
	"encoding/json"
	"time"
)

// SourcesEnabled 全部启用源（按 priority, id 升序）
func (a *App) SourcesEnabled() []map[string]any {
	if v, ok := a.l1.get("sources_enabled"); ok {
		if rows, ok := v.([]map[string]any); ok {
			return rows
		}
	}
	if cached, err := a.Redis.Get("sources_enabled"); err == nil && cached != "" {
		var rows []map[string]any
		if json.Unmarshal([]byte(cached), &rows) == nil {
			a.l1.set("sources_enabled", rows, 5*time.Second)
			return rows
		}
	}
	rows, err := a.DB.Query("SELECT * FROM api_sources WHERE status = 1 ORDER BY priority ASC, id ASC")
	if err != nil {
		return nil
	}
	if b, err := json.Marshal(rows); err == nil {
		a.Redis.SetEX("sources_enabled", 60, string(b))
	}
	a.l1.set("sources_enabled", rows, 5*time.Second)
	return rows
}

// SourceByID 按 id 取单个启用源；不存在返回 nil
//
// 用于探测上游能力等需要单源完整配置的场景。直接复用 SourcesEnabled 的
// 全字段行（SELECT *），不做二次查询，避免与选源路径读到不同数据。
func (a *App) SourceByID(sourceID int) map[string]any {
	for _, s := range a.SourcesEnabled() {
		if intOf(s, "id") == sourceID {
			return s
		}
	}
	return nil
}

// SourcesForUser 当前用户可见源：自有源优先，再全局源
func (a *App) SourcesForUser(userID *int) []map[string]any {
	all := a.SourcesEnabled()
	if userID == nil {
		out := make([]map[string]any, 0, len(all))
		for _, s := range all {
			if IntPtrOf(s, "user_id") == nil {
				out = append(out, s)
			}
		}
		return out
	}
	own := make([]map[string]any, 0, 4)
	global := make([]map[string]any, 0, len(all))
	for _, s := range all {
		suid := IntPtrOf(s, "user_id")
		if suid != nil && *suid == *userID {
			own = append(own, s)
		} else if suid == nil {
			global = append(global, s)
		}
	}
	return append(own, global...)
}

// OwnSources 某用户**自有**源（api_sources.user_id = 该用户）
//
// 详细决策记录已移入知识库与提交说明。
func (a *App) OwnSources(userID *int) []map[string]any {
	if userID == nil || *userID <= 0 {
		return nil
	}
	rows, err := a.DB.Query(
		"SELECT * FROM api_sources WHERE user_id = ? ORDER BY priority ASC, id ASC", *userID)
	if err != nil {
		return nil
	}
	return rows
}

// SourceSupports 源是否支持该模型（models 含 "*" 或明确列出）
//
// 详细决策记录已移入知识库与提交说明。
func SourceSupports(src map[string]any, model string) bool {
	models := jsonStrings(strOf(src, "models"))
	if models == nil || hasWildcard(models) {
		return true
	}
	for _, m := range models {
		if m == model {
			return true
		}
	}
	// 别名命中：本源某个模型对外就叫这个名字
	if _, ok := SourceModelByAlias(src, model); ok {
		return true
	}
	return false
}

// SourceRouteAllowed 当前密钥能否路由到该源
//
// 详细决策记录已移入知识库与提交说明。
func (a *App) SourceRouteAllowed(keyType *int, src map[string]any, userID *int, tierMask *int) bool {
	// 用户自有/赞助绑定的源：不看档位，绑上即用
	suid := IntPtrOf(src, "user_id")
	if suid != nil && userID != nil && *suid == *userID {
		return true
	}
	return a.SourceAllowedForRelay(keyType, src, tierMask, a.userRelayAllowed(userID))
}

// userRelayAllowed 按用户 ID 判定反代权限（等级达最高 或 持有有效反代额度）
//
// 详细决策记录已移入知识库与提交说明。
func (a *App) userRelayAllowed(userID *int) bool {
	if userID == nil || *userID <= 0 {
		return false
	}
	// 2026-12-19：自用模式下付费门槛全开
	if a.SelfUseModeOn() {
		return true
	}
	if u, err := a.UserByID(*userID); err == nil && u != nil {
		if intOf(u, "level") >= LevelMax {
			return true
		}
	}
	return a.UserExtraRelayAllowed(*userID)
}

// SourceRouteAllowedRelay 带「反代权限」的版本
//
// 详细决策记录已移入知识库与提交说明。
func (a *App) SourceRouteAllowedRelay(keyType *int, src map[string]any, userID *int, tierMask *int, relayAllowed bool) bool {
	suid := IntPtrOf(src, "user_id")
	if suid != nil && userID != nil && *suid == *userID {
		return true
	}
	return a.SourceAllowedForRelay(keyType, src, tierMask, relayAllowed)
}
