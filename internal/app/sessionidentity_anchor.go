// 首轮锚点与历史特征（设计 §2.3 / §2.4）。
//
// 从 sessionidentity.go 拆出：锚点的「取哪些消息、怎么规范化」与原生 ID
// 字段表是两套完全独立的规则，混在一个文件里会让两边都难改。
//
// ## 与 v1 的关键差异（设计 §1.3）
//
// v1 累积**全部** system 文本，所以任何后续注入的 system-reminder 都会
// 改变指纹 → 同一会话漂移换号。v2 只取**开头连续**的 system / developer
// 段，之后注入的内容一律不参与 → 锚点稳定。
//
// 代价是「仅靠后续 system 区分」的两段对话会碰撞；这类碰撞由 L3 历史
// 连续性处理（本轮只算特征、不判定），而不是把易变内容塞进指纹。
package app

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"unicode"
)

// tailWindow 尾部特征窗口大小（设计 §2.4 的 M=4）
const tailWindow = 4

// identityMessages 取归一后的 messages 数组。
//
// 优先 ChatBody（已是 messages 形状）；缺失时退回 RawBody 的 messages。
// 非数组 / 空数组 → ok=false，调用方据此不做锚点。
func identityMessages(in IdentityInput) ([]any, bool) {
	if msgs, ok := in.ChatBody["messages"].([]any); ok && len(msgs) > 0 {
		return msgs, true
	}
	if msgs, ok := in.RawBody["messages"].([]any); ok && len(msgs) > 0 {
		return msgs, true
	}
	return nil, false
}

// anchorFromMessages 计算首轮锚点的规范化输入串。
//
// 取：开头**连续**的 system 段 → 开头**连续**的 developer 段 → 第一条
// user 文本。三段用 \x00 分隔（\x00 不会出现在规范化后的文本里，
// 因此不存在拼接歧义）。
//
// **不含**：assistant、tool_calls、工具参数、图片 URL、消息 id、时间戳、
// 模型名、temperature/max_tokens/stream、当前轮内容、后续 system-reminder。
//
// ok=false 表示「拿不到任何锚点素材」（没有 messages、或三段全空）。
func anchorFromMessages(msgs []any) (string, bool) {
	var sysParts, devParts []string
	var firstUser string
	userSeen := false

	for _, m := range msgs {
		mm, ok := m.(map[string]any)
		if !ok {
			continue
		}
		role, _ := mm["role"].(string)
		text := normalizeIdentityText(contentText(mm["content"]))

		switch role {
		case "system":
			if userSeen {
				// 首条 user 之后的 system（system-reminder 之类）**不参与**：
				// 它随时会被注入，参与就必然漂移。
				continue
			}
			if text != "" {
				sysParts = append(sysParts, text)
			}
		case "developer":
			if userSeen {
				continue
			}
			if text != "" {
				devParts = append(devParts, text)
			}
		case "user":
			if !userSeen {
				userSeen = true
				firstUser = text
			}
		}
		// assistant / tool / 其他角色：不参与锚点。
	}

	sys := strings.Join(sysParts, "\x00")
	dev := strings.Join(devParts, "\x00")
	if sys == "" && dev == "" && firstUser == "" {
		return "", false
	}
	return sys + "\x00" + dev + "\x00" + firstUser, true
}

// normalizeIdentityText 规范化文本：折叠连续空白、去除首尾空白。
//
// 规范化规则必须固定，否则同一段对话跨轮会算出不同锚点。这里把
// 空格/制表/换行/全角空格等所有 unicode 空白统一折成单个半角空格。
func normalizeIdentityText(s string) string {
	if s == "" {
		return ""
	}
	var sb strings.Builder
	sb.Grow(len(s))
	space := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			space = true
			continue
		}
		if space {
			sb.WriteByte(' ')
			space = false
		}
		sb.WriteRune(r)
	}
	return sb.String()
}

// historyFeatures 计算历史特征（设计 §2.4）。
//
// 返回：
//
//	historyHMAC —— 「首条 user 之后的历史前缀」的 HMAC，覆盖整个后半段；
//	tailHMAC    —— 「最后 tailWindow 条消息」的 HMAC，用于快速判「尾部重叠」。
//
// 每条消息先各自摘要（role + 规范化文本），再对摘要序列做 HMAC：
// 这样单条超长消息不会把整体输入撑爆，且消息边界清晰（不存在
// 「A 的结尾 + B 的开头」拼出同一串的歧义）。
//
// 本轮**只计算不判定**：没有代际存储，任何 match/restart 结论都是编造。
func historyFeatures(msgs []any, key []byte) (string, string) {
	digests := make([]string, 0, len(msgs))
	firstUser := -1
	for i, m := range msgs {
		mm, ok := m.(map[string]any)
		if !ok {
			digests = append(digests, "")
			continue
		}
		role, _ := mm["role"].(string)
		if role == "user" && firstUser < 0 {
			firstUser = i
		}
		digests = append(digests, messageDigestV2(role, normalizeIdentityText(contentText(mm["content"]))))
	}
	if firstUser < 0 || firstUser+1 >= len(digests) {
		// 还没有「首条 user 之后的历史」：两者都是空串，表示「无历史可证」。
		return "", ""
	}
	hist := strings.Join(digests[firstUser+1:], "\x00")
	start := len(digests) - tailWindow
	if start < 0 {
		start = 0
	}
	tail := strings.Join(digests[start:], "\x00")
	return hmacHex(key, "history|"+hist), hmacHex(key, "tail|"+tail)
}

// messageDigestV2 单条消息的摘要（role + 规范化文本）
func messageDigestV2(role, text string) string {
	sum := sha256.Sum256([]byte(role + "\x00" + text))
	return hex.EncodeToString(sum[:16])
}
