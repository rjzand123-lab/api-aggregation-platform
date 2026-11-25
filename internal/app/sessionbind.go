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
