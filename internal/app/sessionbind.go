// 反代渠道的「会话粘性」与「密钥独占」。
//
// 解决两个真实的风控与配额问题（2026-11-23 需求）：
//
//  ① 会话粘性（session affinity）
//     现状：trySourceKeys 每轮都**随机打乱**密钥顺序，且失败立刻换下一把。
//     后果：同一段对话的第 1 轮打到账号 A、第 2 轮打到账号 B —— 从上游看是
//     「同一台设备、短时间内多个账号交替活跃」，这是非常典型的风控特征
//     （官方本来就不允许第三方反代，这种行为等于主动暴露）。
//     做法：把「会话指纹 → 密钥 id」绑定在 Redis 里（带 TTL），同一会话
//     后续请求优先（或只）用同一把密钥。
//
//  ② 密钥独占（key exclusivity）
//     现状：并发请求会同时选中同一把密钥，把该账号的每日额度快速打满。
//     做法：请求真正发往上游前「租用」该密钥（Redis SetNX + TTL），
//     租约期间其它请求直接越过它，改选其它还有余量的密钥。
//
// 两者都是**开关**，默认关闭；反代渠道（尤其 WorkBuddy 这类每日额度渠道）
// 可在渠道配置里单独打开，两者可同时生效。
//
// 为什么默认关闭：普通 OpenAI 兼容源没有账号维度（一把 key 就是一条通道），
// 打开独占会让并发能力直接退化成「一把 key 同时只能跑一个请求」。
//
// 关联：internal/app/failover.go（消费方）、
//
//	internal/httpsrv/chat.go（会话指纹来源）
package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"
)

// 配置键（settings 表）——全局默认值
const (
	// SettingSessionAffinity 会话粘性全局默认（0 关 / 1 开）
	SettingSessionAffinity = "key_session_affinity"
	// SettingKeyExclusive 密钥独占全局默认（0 关 / 1 开）
	SettingKeyExclusive = "key_exclusive"
)

// 三态覆盖值（api_sources 列）
const (
	// FeatureFollowGlobal 跟随全局默认
	FeatureFollowGlobal = -1
	// FeatureOff 强制关闭
	FeatureOff = 0
	// FeatureOn 强制开启
	FeatureOn = 1
)

const (
	// sessionBindTTL 会话绑定有效期（秒）
	//
	// 30 分钟：覆盖一次正常对话的间隔。太短会在用户思考/走开时失效
	// （然后切到另一个账号，风控特征又出现）。
	//
	// 「用户换新对话时还在用旧账号」不再靠缩短 TTL 解决——那会误伤长对话。
	// 现在靠绑定值里的消息数快照判定（见 sessionBindState），TTL 保持较长。
	sessionBindTTL = 1800
	// keyLeaseTTL 密钥租约有效期（秒）
	//
	// 600 秒起步，并在持有期间每 60 秒续期一次（见 keyLeaseRenewLoop）。
	// 不设更长是因为进程崩溃时最长要等这么久才自动释放。
	keyLeaseTTL = 600
	// keyLeaseRenewEvery 续期间隔
	keyLeaseRenewEvery = 60 * time.Second
)

// SessionAffinityEnabled 该源是否启用会话粘性
//
// 优先级：源级三态（-1/0/1）→ 全局设置 → 默认关。
func (a *App) SessionAffinityEnabled(src map[string]any) bool {
	return a.featureFlag(src, "session_affinity", SettingSessionAffinity)
}

// KeyExclusiveEnabled 该源是否启用密钥独占
func (a *App) KeyExclusiveEnabled(src map[string]any) bool {
	return a.featureFlag(src, "key_exclusive", SettingKeyExclusive)
}

// featureFlag 三态功能开关的统一解析
//
// src 里该列缺省（老库/未迁移）时按「跟随全局」处理，不 panic 也不当成开启。
func (a *App) featureFlag(src map[string]any, column, settingKey string) bool {
	// 源级覆盖优先
	if src != nil {
		if v, ok := src[column]; ok && v != nil {
			n := intOf(src, column)
			switch n {
			case FeatureOn:
				return true
			case FeatureOff:
				return false
			}
			// FeatureFollowGlobal（或其它异常值）落到全局判断
		}
	}
	return a.SettingGet(settingKey, "0") == "1"
}

// ---------------------------------------------------------------- 会话指纹

// SessionFingerprint 从客户端请求推导「同一段对话」的指纹
//
// 取三种来源，按可靠性排序：
//
//  1. 客户端显式会话头（X-Session-Id / X-Conversation-Id / X-Chat-Id）
//     —— 最可靠，但多数客户端不发
//  2. 请求体里的 conversation_id / session_id / chat_id 字段（少数 SDK 带）
//  3. **对话内容指纹**：system 消息 + 第一条 user 消息的哈希
//     —— 多轮对话里这两条始终不变，所以天然是稳定的会话标识
//
// 第 3 条是关键：它不需要客户端配合，对「同一段对话」的判定已经足够准确。
// 不同对话恰好有相同 system+首条 user 的概率极低（哈希碰撞 + 内容雷同）。
//
// 返回空串表示无法识别会话（例如单条无内容的探测请求）——
// 此时不做绑定，行为退回改造前（随机轮换）。
func SessionFingerprint(headers map[string]string, body map[string]any) string {
	// ① 显式头
	for _, k := range []string{"X-Session-Id", "X-Conversation-Id", "X-Chat-Id"} {
		if v := strings.TrimSpace(headers[k]); v != "" {
			return hashStr("h:" + v)
		}
	}
	// ② 请求体里的会话字段
	for _, k := range []string{"conversation_id", "session_id", "chat_id"} {
		if v, ok := body[k].(string); ok {
			if s := strings.TrimSpace(v); s != "" {
				return hashStr("b:" + s)
			}
		}
	}
	// ③ 内容指纹：system + 首条 user
	msgs, _ := body["messages"].([]any)
	if len(msgs) == 0 {
		return ""
	}
	var sys, firstUser string
	for _, m := range msgs {
		mm, ok := m.(map[string]any)
		if !ok {
			continue
		}
		role, _ := mm["role"].(string)
		switch role {
		case "system":
			if sys == "" {
				sys = contentText(mm["content"])
			}
		case "user":
			if firstUser == "" {
				firstUser = contentText(mm["content"])
			}
		}
		if sys != "" && firstUser != "" {
			break
		}
	}
	if firstUser == "" {
		// 没有 user 消息（极少见）：用全部内容的哈希兜底
		if raw, err := json.Marshal(msgs); err == nil {
			return hashStr("m:" + string(raw))
		}
		return ""
	}
	return hashStr("c:" + sys + "\x00" + firstUser)
}

// contentText 把 content（字符串或多模态块数组）拍平成文本
func contentText(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case []any:
		var sb strings.Builder
		for _, b := range t {
			bm, ok := b.(map[string]any)
			if !ok {
				continue
			}
			if s, ok := bm["text"].(string); ok {
				sb.WriteString(s)
			}
		}
		return sb.String()
	}
	return ""
}

// hashStr sha256 → 前 32 位十六进制（够用且键短）
func hashStr(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:16])
}

// ---------------------------------------------------------------- 会话绑定

// sessionBindState 会话绑定的存储值。
//
// 为什么要存 msgCount 而不只存 keyID（2026-11-23 修复「开新会话仍用旧账号」）：
//
//	指纹是 system + 首条 user 的内容哈希。用户开新对话时，**首条 user 常常
//	还是同一句话**（实测：「跑一次全局规则」7 个字符），system 也基本相同，
//	于是新会话算出与旧会话完全相同的指纹 → 直接继承旧绑定 → 新对话的第一条
//	请求就打在旧对话的账号上。
//
//	消息数是天然的会话区分维度：同一段对话的 messages 只增不减（每轮追加
//	user+assistant），而新对话一定从少量消息开始。所以：
//	  · 本次消息数 < 上次记录 → 必然是新对话（消息不可能倒退）→ 不继承
//	  · 本次消息数 >= 上次记录 → 同一对话继续 → 继承
//
//	这样不需要客户端配合，也不误伤长对话。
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
	return "sess:" + itoa(clientKeyID) + ":" + itoa(sourceID) + ":" + fingerprint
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
	if fingerprint == "" || keyID <= 0 {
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
func keyLeaseKey(keyID int) string { return "klease:" + itoa(keyID) }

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

// KeyLeaseRenewLoop 持有期间定期续期，直到 stop 关闭
//
// 为什么要续期：长回答的流式响应可能持续几分钟，而初始 TTL 只有 600 秒；
// 不续期的话租约中途过期，别的请求就会挤进来用同一把密钥。
//
// 调用方必须在 goroutine 里跑它，并在请求结束时 close(stop)。
func (a *App) KeyLeaseRenewLoop(keyID int, stop <-chan struct{}) {
	if keyID <= 0 {
		return
	}
	t := time.NewTicker(keyLeaseRenewEvery)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			a.Redis.SetEX(keyLeaseKey(keyID), keyLeaseTTL, "1")
		}
	}
}

// ---------------------------------------------------------------- 密钥排序

// orderKeysBySession 按会话绑定重排密钥列表
//
// 语义（对应需求里的「根据会话 id 指定密钥」）：
//   - 该会话已绑定到某把密钥，且该密钥在候选列表里 → **只保留它**
//   - 未绑定 → 保持调用方给的顺序（调用方会再随机打乱）
//
// 为什么是「只保留它」而不是「排到最前」（2026-11-24 修正）：
//
//	旧实现只把绑定密钥排到最前，注释理由是「排最前既保证命中同一账号，
//	又保留不可用时的兜底」。实测这个兜底恰恰是**串号的元凶**：
//
//	  47838 key=470 msgs=82   ← 会话 A 在 470
//	  47841 key=469 msgs=84   ← 会话 A 的下一轮！却落到 469（会话 B 的账号）
//
//	原因：470 被**本会话上一请求**的独占租约占着 → 跳过 → 顺位换到 469。
//	前端文案写的是「同一对话固定用同一密钥」，实现却只是「优先」，文案
//	承诺与行为不符，用户看到的就是「明明开了独立，日志里还是同一个账号」。
//
//	现在改为严格锁定：绑定后该会话只用这把密钥。它暂时不可用（冷却/租约/
//	额度）时本会话**宁可返回 429 让客户端重试**，也不换账号——因为换账号
//	正是上游风控要识别的特征，比一次可重试的失败严重得多。
//
// 唯一例外：绑定的密钥已不在候选里（被停用/删除/换源）→ 返回 nil，
// 由调用方走「未绑定」分支重新随机挑一把并重新绑定，否则该会话会永久失败。
func orderKeysBySession(keys []map[string]any, boundKeyID int) []map[string]any {
	if boundKeyID <= 0 || len(keys) <= 1 {
		return keys
	}
	for _, k := range keys {
		if intOf(k, "id") == boundKeyID {
			return []map[string]any{k}
		}
	}
	return nil // 绑定的密钥已不在候选里：交给调用方重新挑并重绑
}
