// 旧格式会话绑定的兼容读取与迁移（2026-11-30 整改 · 第三部分）
//
// ## 旧格式
//
//	键：sess:{clientKeyID}:{sourceID}:{fingerprint}
//	值：{"k":<source_keys.id>,"m":<messages 条数>}
//
// 一个会话可能在**多个源**上各有一条旧绑定（因为旧设计按源隔离）。
// 这正是新设计要消除的语义，但存量数据必须能平滑过渡。
//
// ## 兼容策略
//
//  1. 优先读新键（session_route:*），命中即用。
//  2. 新键不存在时，SCAN 该会话的全部旧键。
//  3. 只有一条有效旧绑定 → 迁移到新键（reason=legacy_migrated）。
//  4. 多条旧绑定指向**同一个 source_id** → 取消息数最大的那条
//     （消息数最大 = 最近被使用过，是确定性的）。
//  5. 多条旧绑定指向**不同 source_id** → 不猜。返回 LegacyConflict，
//     调用方按新会话调度，并把候选写日志供人工裁决。
//
// 第 5 条是产品要求「对无法安全自动决策的旧绑定冲突，保留并报告，
// 不要擅自猜测」的直接实现。
//
// ## 移除条件
//
// 旧键 TTL 为 1800 秒，自然过期。本兼容层应在满足以下任一条件后移除：
//   - 全量旧键扫描为 0（可用 scanLegacyBindings 统计）
//   - 或上线满 48 小时（TTL 的 96 倍，存量必然全部过期）
//
// 本次开发**不删除**生产旧键，只读。
package app

import (
	"encoding/json"
	"log"
	"strings"
)

// legacyBindPrefix 旧键前缀（不含全局前缀）
func legacyBindPrefix(clientKeyID int) string {
	return "sess:" + itoa(clientKeyID) + ":"
}

// legacyBindValue 旧键的值结构
type legacyBindValue struct {
	KeyID    int `json:"k"`
	MsgCount int `json:"m"`
}

// SessionRouteGet 读取会话绑定（新键优先，旧键兜底）
//
// 这是调度侧唯一应该调用的读取入口。
func (a *App) SessionRouteGet(clientKeyID int, fingerprint string) SessionRouteGetResult {
	if a.Redis == nil || clientKeyID <= 0 || fingerprint == "" {
		return SessionRouteGetResult{}
	}
	// ① 新键优先
	if r := a.SessionRouteLoad(clientKeyID, fingerprint); r != nil {
		return SessionRouteGetResult{Route: r}
	}
	// ② 旧键兜底
	return a.sessionRouteFromLegacy(clientKeyID, fingerprint)
}

// sessionRouteFromLegacy 从旧格式键恢复绑定
func (a *App) sessionRouteFromLegacy(clientKeyID int, fingerprint string) SessionRouteGetResult {
	// SCAN 该客户端 Key 下的全部旧键。
	// 用 SCAN 而不是 KEYS：KEYS 在百万键的库上会阻塞 Redis 主线程。
	pattern := legacyBindPrefix(clientKeyID) + "*"
	keys, err := a.Redis.ScanAll(pattern)
	if err != nil || len(keys) == 0 {
		return SessionRouteGetResult{}
	}

	// 只保留指纹匹配的键
	cands := make([]SessionRoute, 0, len(keys))
	for _, k := range keys {
		// 键形如 <prefix>sess:{clientKeyID}:{sourceID}:{fingerprint}
		// 去掉全局前缀后按 ':' 切分
		bare := stripRedisPrefix(k)
		parts := strings.Split(bare, ":")
		if len(parts) != 4 || parts[0] != "sess" {
			continue
		}
		if parts[3] != fingerprint {
			continue
		}
		sourceID := atoiSafe(parts[2])
		if sourceID <= 0 {
			continue
		}
		raw, gerr := a.Redis.Get(SessionRouteKeyLegacyBare(bare))
		if gerr != nil || raw == "" {
			continue
		}
		var v legacyBindValue
		if json.Unmarshal([]byte(raw), &v) != nil || v.KeyID <= 0 {
			continue
		}
		cands = append(cands, SessionRoute{
			Version:         SessionRouteVersion,
			Generation:      1,
			SourceID:        sourceID,
			KeyID:           v.KeyID,
			MessageCount:    v.MsgCount,
			LastSuccessAt:   a.Now().Unix(),
			MigrationReason: MigrateReasonLegacy,
		})
	}
	if len(cands) == 0 {
		return SessionRouteGetResult{}
	}

	// ③ 单一渠道：直接采用（多条同源时取消息数最大的，确定性）
	picked, conflict := pickLegacyCandidate(cands)
	if conflict {
		log.Printf("会话绑定: 旧格式冲突 key=%d fp=%s 发现 %d 条跨渠道绑定，不自动决策，按新会话调度。候选=%s",
			clientKeyID, truncateRunes(fingerprint, 8), len(cands), describeLegacyCands(cands))
		return SessionRouteGetResult{LegacyConflict: true, LegacyCandidates: cands}
	}

	// ④ 迁移到新键（仅在键不存在时写，避免与并发新写冲突）
	created := a.SessionRouteCreate(clientKeyID, fingerprint, &picked, sessionBindTTL)
	if created {
		log.Printf("会话绑定: 旧格式已迁移 key=%d fp=%s src=%d key=%d msgs=%d",
			clientKeyID, truncateRunes(fingerprint, 8), picked.SourceID, picked.KeyID, picked.MessageCount)
		return SessionRouteGetResult{Route: &picked, FromLegacy: true}
	}
	// 创建失败说明并发下别人先写了新键 → 以新键为准
	if r := a.SessionRouteLoad(clientKeyID, fingerprint); r != nil {
		return SessionRouteGetResult{Route: r, FromLegacy: true}
	}
	return SessionRouteGetResult{Route: &picked, FromLegacy: true}
}

// pickLegacyCandidate 从多条旧绑定里确定性地选一条
//
// 返回 (选中项, 是否冲突)。
// 冲突判定：存在**不同 source_id**。同源多条不算冲突（取消息数最大）。
func pickLegacyCandidate(cands []SessionRoute) (SessionRoute, bool) {
	// 按 source_id 分组，看是否只有一个源
	srcSet := map[int]bool{}
	for _, c := range cands {
		srcSet[c.SourceID] = true
	}
	if len(srcSet) > 1 {
		return SessionRoute{}, true
	}
	// 同源：取消息数最大的（最近使用过）
	best := cands[0]
	for _, c := range cands[1:] {
		if c.MessageCount > best.MessageCount {
			best = c
		}
	}
	return best, false
}

// describeLegacyCands 把候选组合压成一行日志文本
func describeLegacyCands(cands []SessionRoute) string {
	var b strings.Builder
	for i, c := range cands {
		if i > 0 {
			b.WriteString(" ")
		}
		b.WriteString("(" + itoa(c.SourceID) + "," + itoa(c.KeyID) + ",m=" + itoa(c.MessageCount) + ")")
	}
	return b.String()
}

// stripRedisPrefix 去掉全局前缀（ScanAll 返回的是带前缀的完整键）
func stripRedisPrefix(key string) string {
	if i := strings.Index(key, "sess:"); i >= 0 {
		return key[i:]
	}
	return key
}

// SessionRouteKeyLegacyBare 旧键的读写入口（传不含前缀的裸键）
//
// 说明：Get 内部会加前缀，所以这里直接返回裸键即可。
func SessionRouteKeyLegacyBare(bare string) string {
	return bare
}

// CountLegacyBindings 统计当前仍存在的旧格式键数量
//
// 用途：判断兼容层何时可以移除（见文件头「移除条件」）。
// 只读，不删除。
func (a *App) CountLegacyBindings() int {
	if a.Redis == nil {
		return 0
	}
	keys, err := a.Redis.ScanAll("sess:*")
	if err != nil {
		return 0
	}
	return len(keys)
}
