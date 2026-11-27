// 会话指纹：把「同一段对话」的不同请求认成同一个会话。
//
// 从 sessionbind.go 拆出（原文件超 200 行硬上限）。
//
// 指纹是会话粘性的地基：认错了会直接导致「新对话用着旧账号」或
// 「同一对话每轮换账号」，前者用户可见（串号），后者触发上游风控。
package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
)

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
	// ③ 内容指纹：system + 首条 user + 首条 assistant
	//
	// **为什么要加首条 assistant（2026-11-28 修复「新开对话仍用旧账号」）**：
	//
	// 只用 system + 首条 user 时，两个「都发你好」的新对话指纹完全相同，
	// 于是第二个对话直接继承第一个的绑定——用户明明开了新对话，
	// 却用着上一个对话的账号。实测复现：两段 [system,你好] 指纹逐字节相同。
	//
	// 加上首条 assistant 后，两个对话一旦各自拿到回复（内容通常不同），
	// 指纹就分开了。首条 assistant 在多轮里同样恒定（客户端每次回传完整
	// 历史，历史不会改写），所以不会破坏「同一对话指纹稳定」。
	//
	// 注意：首条 assistant 为空（还没回复）时它不贡献区分度——
	// 那种情况由「消息数过少不绑定」兜底，见 sessionbind_part2.go 的
	// sessionBindMinMsgs。
	msgs, _ := body["messages"].([]any)
	if len(msgs) == 0 {
		return ""
	}
	var sys, firstUser, firstAsst string
	asstSeen := false
	for _, m := range msgs {
		mm, ok := m.(map[string]any)
		if !ok {
			continue
		}
		role, _ := mm["role"].(string)
		switch role {
		case "system":
			// **累积全部 system，不只首条**：
			// 多段对话可能共用首条 system（工具注入的固定 prompt），差异在
			// 后续的 system 里（如用户自定义规则）。只取首条会让它们碰撞。
			sys += contentText(mm["content"]) + "\x00"
		case "user":
			if firstUser == "" {
				firstUser = contentText(mm["content"])
			}
		case "assistant":
			// 只认第一条：它是「这个对话的第一个回复」，后续轮次不会改写它。
			//
			// 用**整条消息**序列化而不是只取 content：纯 tool_calls 的 assistant
			// content 为空串，只取 content 的话它对指纹毫无贡献，而带工具的
			// 客户端恰恰最容易出现「开场白相同」的情况（工具 prompt 恒定）。
			if !asstSeen {
				d := messageDigest(mm)
				// **空 assistant 不贡献区分度**：既无 content 也无 tool_calls 的
				// assistant 在每条对话里摘要都一样，把它当「已出现」会让指纹退化
				// 成「只有 system + 首条 user」，碰撞照旧。此时继续往后找真正
				// 有内容的 assistant；整段都没有则 asstSeen 保持 false → 不绑定。
				if !isEmptyAssistant(mm) {
					asstSeen = true
					firstAsst = d
				}
			}
		}
		if sys != "" && firstUser != "" && asstSeen {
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
	// **还没有 assistant 回复 → 指纹不可靠，直接返回空串（=不绑定）**
	//
	// 这是「新开对话发你好却绑到上一个对话账号」的确定性修复：
	// 一段只有 system + 你好 的请求，与另一段完全相同的请求在字节层面
	// 无法区分——服务端没有任何信息能判断它们是两个会话。
	// 所以**第一轮根本不参与绑定**（不读也不写），等第二轮拿到 assistant
	// 回复后再绑：那时两段对话的回复内容通常不同，指纹自然分开。
	//
	// 代价：首轮不粘性。但首轮本来就没有「已建立的账号」可粘，
	// 而误绑的代价是用户新开对话却用着旧对话的账号（正是本次要修的问题）。
	if !asstSeen {
		return ""
	}
	return hashStr("c2:" + sys + "\x00" + firstUser + "\x00" + firstAsst)
}

// isEmptyAssistant assistant 消息是否「空」（既无文本也无 tool_calls）
//
// 空的 assistant 对会话区分毫无价值：它在任何对话里长得一模一样。
// 把它排除在「已出现」之外，指纹才会继续等到真正有内容的回复。
func isEmptyAssistant(m map[string]any) bool {
	if strings.TrimSpace(contentText(m["content"])) != "" {
		return false
	}
	if tcs, ok := m["tool_calls"].([]any); ok && len(tcs) > 0 {
		return false
	}
	return true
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

// messageDigest 整条消息的稳定摘要（含 role/content/tool_calls 等全部字段）
//
// 为什么不能只取 content：纯 tool_calls 的 assistant 消息 content 是空串，
// 只取 content 会让它对指纹零贡献；而带工具的客户端恰恰开场白最雷同
// （同一套工具 prompt），最需要 assistant 这一维来区分。
//
// encodeJSON 会按 map key 排序（Go 的 json.Marshal 对 map 保证有序），
// 所以同一内容每次得到相同摘要，指纹稳定。
func messageDigest(m map[string]any) string {
	b, err := encodeJSON(m)
	if err != nil {
		return contentText(m["content"])
	}
	return hashStr(string(b))
}

// hashStr sha256 → 前 32 位十六进制（够用且键短）
func hashStr(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:16])
}

