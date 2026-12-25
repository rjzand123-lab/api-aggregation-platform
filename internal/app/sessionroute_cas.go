// 全局会话绑定的原子读写（Lua CAS）
//
// ## 要解决的并发缺陷
//
// 详细决策记录已移入知识库与提交说明。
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
// 详细决策记录已移入知识库与提交说明。
func (a *App) SessionRouteRefresh(clientKeyID int, fingerprint string, expect *SessionRoute,
	msgCount int, model string, now time.Time, ttl int) bool {
	if a.Redis == nil || clientKeyID <= 0 || fingerprint == "" || !expect.Valid() {
		return false
	}
	v, err := a.Redis.Do("EVAL", sessionRouteRefreshScript, 1,
		a.Redis.Key(SessionRouteKey(clientKeyID, fingerprint)),
		ttl, Itoa(expect.SourceID), Itoa(expect.KeyID),
		Itoa(msgCount), Itoa64(now.Unix()), model, Itoa64(now.Unix()+int64(ttl)))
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
// 详细决策记录已移入知识库与提交说明。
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

// SessionRouteTouch 成功后的绑定收尾：组合未变则推进水位并续 TTL（不动 generation），
// 组合变化则 CAS 替换并 generation +1。详细决策记录已移入知识库与提交说明。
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
	// 审计扩展字段随新绑定一起落盘（空值不覆盖缺省）
	copySessionRouteAuditFields(next, prev, cur, ttl, now)
	return a.SessionRouteCAS(clientKeyID, fingerprint, next, expectGen, prev, ttl)
}

// copySessionRouteAuditFields 把阶段 4 扩展字段与过期时间写入新绑定。
// 会话 ID 来源优先取 cur，其次沿用 prev；过期时间固定为 now + ttl。
func copySessionRouteAuditFields(next, prev, cur *SessionRoute, ttl int, now time.Time) {
	if next == nil {
		return
	}
	if cur != nil {
		next.SessionID = firstNonEmpty(cur.SessionID, next.SessionID)
		next.Source = firstNonEmpty(cur.Source, next.Source)
		if cur.ProviderID > 0 {
			next.ProviderID = cur.ProviderID
		}
		next.AccountKey = firstNonEmpty(cur.AccountKey, next.AccountKey)
		next.UpstreamModel = firstNonEmpty(cur.UpstreamModel, next.UpstreamModel)
		next.PublicModel = firstNonEmpty(cur.PublicModel, next.PublicModel)
		if cur.CapabilitySnapshotID > 0 {
			next.CapabilitySnapshotID = cur.CapabilitySnapshotID
		}
	}
	if prev != nil && next.SessionID == "" {
		next.SessionID, next.Source = prev.SessionID, prev.Source
	}
	if next.InvalidatedReason == "" {
		next.InvalidatedReason = next.MigrationReason
	}
	if ttl > 0 {
		next.ExpiresAt = now.Unix() + int64(ttl)
	}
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
