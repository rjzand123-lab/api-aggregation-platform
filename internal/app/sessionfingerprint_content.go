// 内容指纹：system + 首条 user + 首条 assistant 的哈希。
//
// 从 sessionfingerprint.go 拆出（原文件超 240 行死线）。
//
// 这是「客户端不配合发任何会话头」时的兜底——绝大多数客户端属于此类。
package app

import (
	"encoding/json"
	"strings"
)

// contentFingerprint 内容指纹（system + 首条 user + 首条 assistant）
//
// 为什么要首条 assistant（2026-11-28 修复「新开对话仍用旧账号」）：
//
//	只用 system + 首条 user 时，两个「都发你好」的新对话指纹完全相同，
//	于是第二个对话直接继承第一个的绑定——用户明明开了新对话，
//	却用着上一个对话的账号。实测复现：两段 [system,你好] 指纹逐字节相同。
//
//	加上首条 assistant 后，两个对话一旦各自拿到回复（内容通常不同），
//	指纹就分开了。首条 assistant 在多轮里同样恒定（客户端每次回传完整
//	历史，历史不会改写），所以不会破坏「同一对话指纹稳定」。
func contentFingerprint(body map[string]any) string {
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
