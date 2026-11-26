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
			if intPtrOf(s, "user_id") == nil {
				out = append(out, s)
			}
		}
		return out
	}
	own := make([]map[string]any, 0, 4)
	global := make([]map[string]any, 0, len(all))
	for _, s := range all {
		suid := intPtrOf(s, "user_id")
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
// 与 SourcesForUser 的区别：那个是「路由视角」（本人源 + 全部全局源，用于选源），
// 这个是「管理视角」（只有本人建的源）。
//
// 用户端「我的 API 源」页面必须用这个：全局源属于管理员后台配置，含上游
// base_url / 真实模型名 / model_map / model_aliases，返回给普通用户等于泄露
// 管理端的整份渠道清单（实际发生过）。而该页面的编辑/测试/删除全都按
// user_id 校验归属，全局源在那里本来就不可操作，列出来只有害处。
//
// nil 或 <=0 的 userID 一律返回空（全局源没有「本人」语义）。
//
// 这里**不过滤 status**：用户端「我的 API 源」要能看到自己停用的源并重新启用，
// 前端还按 status 统计「启用 N · 停用 N」。SourcesEnabled 只取 status=1，
// 直接复用它会让停用源从列表里彻底消失（用户以为被删了）。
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
// 模块 F（源级别名）：声明了该别名的源同样算「支持」。
// 例如源 models=["deepseek-v4.1-flash"]、别名 {"deepseek-v4.1-flash":"deepseek-flash"}，
// 客户端请求 deepseek-flash 时本源必须进候选——否则别名永远选不到这个源，
// 「跨上游同名故障转移」就不成立。真名请求依旧可用（显式名字优先）。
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
// 反代权限在此**自动解析**（按 userID 查该用户的等级与额外额度），
// 因此所有既有调用点无需改签名就能获得「额度授予的反代权限」。
//
// 为什么不要求调用方传 relayAllowed：这条路径有 10+ 个调用点
// （选源/备源/冷却扫描/模型列表/族名解析），任何一处漏传都会造成
// 「有的接口能用反代、有的不能」的不一致。把判定收口到本函数，
// 调用方只关心「这个源能不能用」，不必关心反代是怎么算出来的。
func (a *App) SourceRouteAllowed(keyType *int, src map[string]any, userID *int, tierMask *int) bool {
	// 用户自有/赞助绑定的源：不看档位，绑上即用
	suid := intPtrOf(src, "user_id")
	if suid != nil && userID != nil && *suid == *userID {
		return true
	}
	return a.SourceAllowedForRelay(keyType, src, tierMask, a.userRelayAllowed(userID))
}

// userRelayAllowed 按用户 ID 判定反代权限（等级达最高 或 持有有效反代额度）
//
// 超级密钥（userID=nil）返回 false 不表示「无权限」——它在
// SourceAllowedForRelay 里因 keyType=nil 已直接放行，这里不必重复。
//
// 2026-11-27：门槛由 `level >= 4` 改为 `level >= LevelMax`（=3「最高」），
// 与 UserRelayAllowed 保持同一口径（历史 level=4 已迁移到 3）。
func (a *App) userRelayAllowed(userID *int) bool {
	if userID == nil || *userID <= 0 {
		return false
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
// relayAllowed 由调用方按「用户等级 >= 4 或持有有效反代额度」算出
// （见 App.ClientRelayAllowed）。为什么要单独传参而不是塞进 keyType：
//
//	keyType 是密钥的**固有属性**（建密钥时定死，存库），而反代额度是
//	**会失效的临时授权**（token 用完就收回）。把额度折算进 keyType 就等于
//	把临时授权写进固有属性，额度失效后必须回头改库才能收回——那正是
//	我们极力避免的「需要补偿的中间态」。
//
// 传参则每次请求实时算，额度失效当次即回落。
func (a *App) SourceRouteAllowedRelay(keyType *int, src map[string]any, userID *int, tierMask *int, relayAllowed bool) bool {
	suid := intPtrOf(src, "user_id")
	if suid != nil && userID != nil && *suid == *userID {
		return true
	}
	return a.SourceAllowedForRelay(keyType, src, tierMask, relayAllowed)
}
