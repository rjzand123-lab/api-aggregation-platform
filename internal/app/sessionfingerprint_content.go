// 内容指纹：system + 首条 user（+ 首条 assistant 若有）的哈希。
//
// 从 sessionfingerprint.go 拆出（原文件超 240 行死线）。
//
// 这是「客户端不配合发任何会话头」时的兜底——绝大多数客户端属于此类。
package app

import (
	"encoding/json"
	"strings"
)

// contentFingerprint 内容指纹
//
// 2026-11-28 修正：**单轮请求（无 assistant）也要能绑定**。
//
// 原实现要求「必须有 assistant 回复」才生成指纹，理由是「只有 system +
// 你好 的两段请求在字节层面无法区分，误绑会让新对话用旧账号」。
// 那个理由对**交互式多轮对话**成立，但对**子代理单轮任务**是有害的：
//
//	子代理大多是「派发 → 干完 → 返回」的一次性请求，只有 system + user。
//	指纹恒为空 → 永不绑定 → 每一轮都重新洗牌挑密钥。
//	多个子代理并发时，从上游看就是「同一设备上多个账号同时活跃」，
//	而这正是反代渠道被风控识别的典型特征。
//
// 现在的判据改为「内容是否足够独特」：
//
//	有 assistant      → 用 system + 首条 user + 首条 assistant（最稳）
//	无 assistant      → 用 system + 首条 user，但要求 user 内容足够长
//	                    （见 singleTurnMinRunes），避免「你好」这类通用开场
//	                    把无关对话绑到一起
//
// 这样单轮子代理能稳定在自己挑的账号上，而「都发你好」的交互式新对话
// 仍然不会互相串号——因为它们的 user 内容太短，不参与绑定。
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
				// 有内容的 assistant。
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
	if asstSeen {
		return hashStr("c3:" + sys + "\x00" + firstUser + "\x00" + firstAsst)
	}
	// 单轮：内容足够独特才绑定
	//
	// 阈值见 singleTurnMinRunes。不设阈值的话，「你好」「在吗」这类
	// 通用开场会让所有新对话绑到同一个账号上——那正是原实现禁用单轮
	// 绑定的原因，现在用长度判据把它精确地挡在门外。
	if len([]rune(firstUser)) < singleTurnMinRunes {
		return ""
	}
	return hashStr("s3:" + sys + "\x00" + firstUser)
}

// singleTurnMinRunes 单轮请求参与绑定所需的最小 user 内容长度（按 rune 计）
//
// 取 24：实测「你好」「帮我写个函数」这类通用开场都远低于此，
// 而子代理的真实任务描述（「检查 internal/app/foo.go 的实现」）通常超过。
//
// 这个阈值的意义是**区分「通用寒暄」与「具体任务」**，不是长度本身：
// 具体任务天然更长，且不同任务的内容几乎不可能相同。
const singleTurnMinRunes = 24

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
