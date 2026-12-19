// 反代渠道的「会话粘性」与「密钥独占」。
// 详细决策记录已移入知识库与提交说明。
package app

import (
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
// 详细决策记录已移入知识库与提交说明。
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

// ---------------------------------------------------------------- 会话绑定

// ---- 合并自 sessionbind_part2.go ----

// 本文件由 sessionbind.go 按职责拆分而来（原文件超 200 行硬上限）。

// sessionBindState 会话绑定的存储值。
// 详细决策记录已移入知识库与提交说明。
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
// 详细决策记录已移入知识库与提交说明。
func sessionBindKey(clientKeyID, sourceID int, fingerprint string) string {
	return "sess:" + Itoa(clientKeyID) + ":" + Itoa(sourceID) + ":" + fingerprint
}

// SessionBindGet 查该会话在**该源**上已绑定的密钥 id（0 = 未绑定或已判定为新对话）
// 详细决策记录已移入知识库与提交说明。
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

// ---- 合并自 sessionbind_part3.go ----

// 本文件由 sessionbind.go 按职责拆分而来（原文件超 200 行硬上限）。

// KeyLeaseRenewLoop 持有期间定期续期，直到 stop 关闭
// 详细决策记录已移入知识库与提交说明。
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
// 详细决策记录已移入知识库与提交说明。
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
