// 全局会话绑定的原子读写（Lua CAS）
//
// ## 要解决的并发缺陷
//
// 改造前 SessionBindSet（sessionbind_part2.go:114）是裸 SETEX：
//
//	a.Redis.SetEX(key, ttl, json)   // 无条件覆盖
//
// 问题（2026-11-30 审计确认）：
//
//  1. 两个请求同时首次建绑 → 都洗牌选中不同账号 → 后写覆盖先写，
//     最终绑定是「运气决定」，且两个请求都以为自己绑定成功。
//  2. 慢请求完成后覆盖新绑定：请求 A 打到账号 741 卡了 30 秒，
//     期间请求 B 因 741 失效迁移到 742 并写绑；A 最终成功返回，
//     用旧数据把绑定改回 741 —— 新绑定被旧请求反向覆盖。
//  3. TTL 刷新与水位更新需要原子完成，否则慢请求会把水位写小。
//
// ## 三个 Lua 脚本的分工
//
//	create：仅在键不存在时创建（NX 语义 + 内容校验）
//	refresh：校验组合后推进消息/成功时间水位并续 TTL，**不改变**组合与 generation
//	cas：校验期望 generation + 期望组合后才替换，generation +1
//
// ## 为什么必须校验「期望组合」而不只校验 generation
//
// 场景：请求 A 期望 (79,741,gen=5)。在 A 执行 CAS 之前，
// 另一个请求已把绑定迁移成 (79,742,gen=6)。
// 若只校验 generation，A 的 gen=5 不匹配 → 拒绝，正确。
// 但如果 A 读到的是 gen=6 之后又重试，就会拿新 generation 去写旧组合。
// 因此 CAS 同时校验 source_id + key_id，任何一项不符都拒绝。
package app

import (
	"encoding/json"
	"log"
	"time"
)

// SessionRouteLoad 读取全局绑定（不做旧键兼容，兼容在 sessionroute_legacy.go）
func (a *App) SessionRouteLoad(clientKeyID int, fingerprint string) *SessionRoute {
	if a.Redis == nil || clientKeyID <= 0 || fingerprint == "" {
		return nil
	}
	raw, err := a.Redis.Get(SessionRouteKey(clientKeyID, fingerprint))
	if err != nil || raw == "" {
		return nil
	}
	return decodeSessionRoute(raw)
}

// decodeSessionRoute 解析绑定 JSON；解析失败或结构非法返回 nil
func decodeSessionRoute(raw string) *SessionRoute {
	var r SessionRoute
	if json.Unmarshal([]byte(raw), &r) != nil {
		return nil
	}
	if !r.Valid() {
		// 半绑定（只有源或只有账号）一律视为无效：
		// 宁可重新调度，也不能拿半条绑定去发请求。
		return nil
	}
	return &r
}

// SessionRouteCreate 首次建立绑定（并发安全）
//
// 只在键不存在时写入。并发首次请求里只有一个成功，其余返回 false。
// 返回 false 不表示失败——调用方应重新读取绑定并沿用胜出者的选择，
// 这保证「首次并发创建最终只有一个有效绑定」。
func (a *App) SessionRouteCreate(clientKeyID int, fingerprint string, r *SessionRoute, ttl int) bool {
	if a.Redis == nil || clientKeyID <= 0 || fingerprint == "" || !r.Valid() {
		return false
	}
	b, err := json.Marshal(r)
	if err != nil {
		return false
	}
	v, err := a.Redis.Do("EVAL", sessionRouteCreateScript, 1,
		a.Redis.Key(SessionRouteKey(clientKeyID, fingerprint)), string(b), ttl)
	if err != nil {
		log.Printf("会话绑定: 创建失败 key=%d fp=%s err=%v", clientKeyID, TruncRunes(fingerprint, 8), err)
		return false
	}
	n, _ := v.(int64)
	return n == 1
}

// SessionRouteRefresh 校验组合后推进水位并续 TTL
//
// 成功请求的正常路径：绑定没变，但消息数与最近成功时间要前进。
// message_count / last_success_at 在 Lua 内取 max，慢请求无法把水位写小；
// last_model 非空时更新。generation、bound_at、source_id、key_id 不变。
// 组合不符返回 false，且不写任何字段。
func (a *App) SessionRouteRefresh(clientKeyID int, fingerprint string, expect *SessionRoute,
	msgCount int, model string, now time.Time, ttl int) bool {
	if a.Redis == nil || clientKeyID <= 0 || fingerprint == "" || !expect.Valid() {
		return false
	}
	v, err := a.Redis.Do("EVAL", sessionRouteRefreshScript, 1,
		a.Redis.Key(SessionRouteKey(clientKeyID, fingerprint)),
		ttl, Itoa(expect.SourceID), Itoa(expect.KeyID),
		Itoa(msgCount), Itoa64(now.Unix()), model)
	if err != nil {
		return false
	}
	n, _ := v.(int64)
	return n == 1
}

// SessionRouteCAS 带 generation + 组合校验的替换
//
// expectGen < 0 表示「键必须不存在」；否则必须是当前 generation。
// expect 非 nil 时同时校验 source_id 与 key_id。
//
// 这是防止「旧请求完成后反向覆盖新绑定」的唯一手段：
// 旧请求手里的 generation 已经过期 → CAS 拒绝 → 新绑定不受影响。
func (a *App) SessionRouteCAS(clientKeyID int, fingerprint string, next *SessionRoute, expectGen int64, expect *SessionRoute, ttl int) bool {
	if a.Redis == nil || clientKeyID <= 0 || fingerprint == "" || !next.Valid() {
		return false
	}
	b, err := json.Marshal(next)
	if err != nil {
		return false
	}
	expSrc, expKey := "0", "0"
	if expect.Valid() {
		expSrc, expKey = Itoa(expect.SourceID), Itoa(expect.KeyID)
	}
	v, err := a.Redis.Do("EVAL", sessionRouteCASScript, 1,
		a.Redis.Key(SessionRouteKey(clientKeyID, fingerprint)),
		string(b), ttl, Itoa64(expectGen), expSrc, expKey)
	if err != nil {
		log.Printf("会话绑定: CAS 失败 key=%d fp=%s err=%v", clientKeyID, TruncRunes(fingerprint, 8), err)
		return false
	}
	n, _ := v.(int64)
	return n == 1
}

// SessionRouteTouch 成功后的绑定收尾
//
// 两种情形：
//   - 组合未变（命中绑定）：推进水位并续 TTL，不动 generation —— 避免无意义的代数膨胀
//   - 组合变化（迁移）：CAS 替换，generation +1
//
// 为什么组合未变时不递增 generation：generation 的语义是「绑定的第几代」，
// 同组合续期不是新的一代；频繁递增会让并发校验更难命中。
func (a *App) SessionRouteTouch(clientKeyID int, fingerprint string, prev, cur *SessionRoute, msgCount int, model, reason string, ttl int) bool {
	if a.Redis == nil || !cur.Valid() {
		return false
	}
	now := a.Now()
	// 组合未变：推进水位并续期
	if prev.Valid() && prev.SourceID == cur.SourceID && prev.KeyID == cur.KeyID {
		return a.SessionRouteRefresh(clientKeyID, fingerprint, prev, msgCount, model, now, ttl)
	}
	// 组合变化：CAS 替换
	var next *SessionRoute
	var expectGen int64
	if prev.Valid() {
		next = migratedSessionRoute(prev, cur.SourceID, cur.KeyID, msgCount, model, reason, now)
		expectGen = prev.Generation
	} else {
		next = newSessionRoute(cur.SourceID, cur.KeyID, msgCount, model, now)
		expectGen = -1 // 键必须不存在
	}
	return a.SessionRouteCAS(clientKeyID, fingerprint, next, expectGen, prev, ttl)
}

// SessionRouteTTL 当前绑定剩余寿命（秒，-1 = 无键）
func (a *App) SessionRouteTTL(clientKeyID int, fingerprint string) int64 {
	if a.Redis == nil || clientKeyID <= 0 || fingerprint == "" {
		return -1
	}
	n, err := a.Redis.TTL(SessionRouteKey(clientKeyID, fingerprint))
	if err != nil {
		return -1
	}
	return n
}
