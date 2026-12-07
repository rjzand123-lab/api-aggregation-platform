// 本文件由 sessionbind.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"encoding/json"
	"strings"
)

// sessionBindState 会话绑定的存储值。
//
// 为什么要存 msgCount 而不只存 keyID：
//
//	它是一道**二重保险**，专门对付「指纹相同但其实是新对话」的剩余情形：
//
//	  · 内容指纹（system + 首条 user + 首条 assistant）已经挡住了绝大部分
//	    「都发你好」的误绑——首轮无 assistant 时根本不生成指纹（不绑定），
//	    有 assistant 后两段对话的回复内容通常不同，指纹自然分开。
//	  · 但走**显式会话头**（X-Session-Id 等）时首轮就有指纹。此时若客户端
//	    在同一个 session id 下「重置对话」（很多 CLI 的 /clear 就是这样，
//	    头不变、messages 清空重来），指纹不变而内容全新——只能靠消息数识别。
//
//	判据：同一段对话的 messages 只增不减（每轮追加 user+assistant），
//	而新对话/重置对话一定从少量消息开始。所以：
//	  · 本次消息数 < 上次记录 → 新对话（消息不可能倒退）→ 不继承
//	  · 本次消息数 >= 上次记录 → 同一对话继续 → 继承
type sessionBindState struct {
	// KeyID 绑定的上游密钥 id
	KeyID int `json:"k"`
	// MsgCount 上次该会话的 messages 条数（用于识别「换了新对话」）
	MsgCount int `json:"m"`
}

// parseSessionBindState 解析绑定值；兼容旧格式（纯数字 = 只有 keyID）
//
// 兼容旧值很重要：升级瞬间 Redis 里可能还是纯 "472"，若解析失败会被当成
// 未绑定 → 所有进行中的对话集体换账号，反而制造风控特征。
func parseSessionBindState(raw string) sessionBindState {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return sessionBindState{}
	}
	// 旧格式：纯整数
	if n := atoiSafe(raw); n > 0 {
		return sessionBindState{KeyID: n}
	}
	var st sessionBindState
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		return sessionBindState{}
	}
	return st
}

// countMsgList 数 messages 数组的条数（会话区分用；非数组/缺失返回 0）
func countMsgList(v any) int {
	list, ok := v.([]any)
	if !ok {
		return 0
	}
	return len(list)
}

// sessionBindKey 会话绑定键（客户端密钥 id + 源 id + 会话指纹）
//
// 为什么必须掺 clientKeyID：会话指纹是内容哈希，两个不同用户**可能**发同一段
// 提示词（比如都用同一个模板）。不隔离的话，用户 A 的对话会把用户 B 的请求
// 绑到 A 的账号上——既串号又不安全。
//
// 为什么还必须掺 sourceID（2026-11-23 修复「同一对话仍换账号」）：
//
//	密钥 id 是 source_keys 表的全局主键，**不同源之间不通用**。若绑定键不含
//	源 id，一次 failover 切到备源（源 9）并成功后，会把绑定写成源 9 的密钥 id
//	（如 402）；之后回到源 79 读到的就是 402 —— 而 402 根本不在源 79 的候选
//	列表里，orderKeysBySession 找不到它，只能退回随机顺序 → 账号漂移。
//
//	实测证据（2026-11-23 22:47）：
//	  47078 源79 密钥469 → 写入 {k:469}
//	  47079 源9  密钥402 → 覆盖成 {k:402}   ← 跨源污染
//	  47080 源9  密钥404 → 覆盖成 {k:404}
//	  47081 源79 密钥473 ← 读到 404，不在源79候选里 → 随机挑了 473
//	  47082 源79 密钥469 ← 重新绑定后回到 469
//
//	掺入源 id 后，每个源各自维护自己的绑定，互不干扰。
func sessionBindKey(clientKeyID, sourceID int, fingerprint string) string {
	return "sess:" + Itoa(clientKeyID) + ":" + Itoa(sourceID) + ":" + fingerprint
}

// SessionBindGet 查该会话在**该源**上已绑定的密钥 id（0 = 未绑定或已判定为新对话）
//
// sourceID 必须传：密钥 id 在不同源之间不通用，绑定必须按源隔离
// （否则 failover 切源会互相覆盖，详见 sessionBindKey 注释）。
// msgCount 为本次请求的 messages 条数。若比上次记录的**少**，说明消息数
// 回退了 —— 同一段对话不可能变短，故判定为「新的对话」，返回 0 不继承。
// msgCount 传 0 表示调用方不提供该信息（退回旧行为：只按指纹绑定）。
func (a *App) SessionBindGet(clientKeyID, sourceID int, fingerprint string, msgCount int) int {
	if fingerprint == "" {
		return 0
	}
	// 未接 Redis 时无绑定（单测 / 安装向导阶段）。
	// 2026-11-30 修复：改造前直接解引用 nil Pool 会 panic。
	if a.Redis == nil {
		return 0
	}
	raw, err := a.Redis.Get(sessionBindKey(clientKeyID, sourceID, fingerprint))
	if err != nil {
		return 0
	}
	st := parseSessionBindState(raw)
	if st.KeyID <= 0 {
		return 0
	}
	// 消息数回退 → 新对话，不继承旧账号
	if msgCount > 0 && st.MsgCount > 0 && msgCount < st.MsgCount {
		return 0
	}
	return st.KeyID
}

// SessionBindSet 把会话在该源上绑定到某密钥（续期 TTL，同时记录本次消息数）
func (a *App) SessionBindSet(clientKeyID, sourceID int, fingerprint string, keyID int, msgCount int) {
	if fingerprint == "" || keyID <= 0 || a.Redis == nil {
		return
	}
	b, err := json.Marshal(sessionBindState{KeyID: keyID, MsgCount: msgCount})
	if err != nil {
		return
	}
	a.Redis.SetEX(sessionBindKey(clientKeyID, sourceID, fingerprint), sessionBindTTL, string(b))
}

// ---------------------------------------------------------------- 密钥租约

// keyLeaseKey 密钥租约键
func keyLeaseKey(keyID int) string { return "klease:" + Itoa(keyID) }

// KeyLeaseAcquire 尝试租用某密钥；成功返回 true
//
// 用 SetNX（不存在才写入）：并发请求里只有一个能拿到，其它直接 false → 跳过。
// 这正是「某密钥正在被使用，其它请求暂时不用它」的实现。
func (a *App) KeyLeaseAcquire(keyID int) bool {
	if keyID <= 0 {
		return false
	}
	ok, err := a.Redis.SetNXEx(keyLeaseKey(keyID), "1", keyLeaseTTL)
	if err != nil {
		// Redis 不可用时**放行**而不是拒绝：独占是优化项，
		// 不能因为缓存故障让所有请求都选不到密钥（那会变成全站 429）。
		return true
	}
	return ok
}

// KeyLeaseRelease 释放租约（请求结束必须调用，失败也不影响正确性——TTL 兜底）
func (a *App) KeyLeaseRelease(keyID int) {
	if keyID <= 0 {
		return
	}
	a.Redis.Del(keyLeaseKey(keyID))
}

// KeyLeaseActive 该密钥当前是否被占用
func (a *App) KeyLeaseActive(keyID int) bool {
	if keyID <= 0 {
		return false
	}
	ttl, err := a.Redis.TTL(keyLeaseKey(keyID))
	if err != nil {
		return false
	}
	return ttl != -2
}
