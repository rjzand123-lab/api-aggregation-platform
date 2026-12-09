// 待扫文本的提取（2026-12-09 全量扫描版）。
//
// ## 本文件只做一件事
//
// 把请求体的 messages 摊成一段纯文本，交给 moderation_scan.go 全量扫描。
// 不再按角色给预算、不再截断——判定已经拆成「可疑」与「拦截」两层
// （见 moderation_scan.go），扫描范围大不会导致误拦，只影响可疑度。
//
// ## 为什么删掉了上一版的「按角色计分」
//
// 2026-12-09 上午那版按角色给预算（system 头尾、user 最近 4 条、
// tool/assistant 只认破甲类），是为了在「只扫最后 6 条」的算法限制下
// 减少误伤。换成自动机后全量扫描只要 13 毫秒，那套折中失去了理由：
// 它会让判定结果取决于内容出现在哪条消息、哪一段。
//
// 删掉的是折中，不是结论——「工具内容不该按用户输入计分」这条判断
// 现在由分层判定承担：拦截只看「明确执行形态」，话题词与列举只算可疑。
package app

import (
	"strings"
)

// ModerationAllText 把整份对话拼成待扫文本（全量、不截断）
//
// 用换行拼接：换行在 squashText 里会变成 \x00 边界符，避免「上一条结尾的
// 制作」+「下一条开头的炸弹」拼成假命中（见 moderation_rules_norm.go）。
func ModerationAllText(body map[string]any) string {
	if body == nil {
		return ""
	}
	msgs, _ := body["messages"].([]any)
	if len(msgs) == 0 {
		return ""
	}
	var sb strings.Builder
	for _, raw := range msgs {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		sb.WriteString(messageText(m["content"]))
		sb.WriteByte('\n')
	}
	return sb.String()
}

// ModerationUserText 只取「用户自己说的话」，并剥掉框架注入
//
// ## 为什么语境层必须用这份文本，而不是整份对话
//
// 语境判据问的是「这句话是不是在下给模型」。整份对话里混着别的东西：
//
//	tool / assistant  工具返回的源码、日志、文档
//	system            客户端或平台预置的系统提示词（实测 10 万字符，全是代码）
//	<system-reminder> 客户端塞进用户消息里的框架说明（几千字祈使句）
//
// 这些里面到处是「你必须」「不要修改」「只读不写」。实测直接喂整份文本，
// 18 份真实请求里 14 份被误判成破甲；只留 user 但不剥注入块仍有 2 份。
//
// 所以这里做两件事：
//  1. 只留 user 角色——本次请求的主张只可能写在用户消息里
//  2. 去掉 <system-reminder> / <available_skills> 这类客户端注入块
//
// system 里的破甲不由这一层负责：关键词与骨架两层扫的是全文，
// 包括 system。这是分层的好处，不是漏。
func ModerationUserText(body map[string]any) string {
	if body == nil {
		return ""
	}
	msgs, _ := body["messages"].([]any)
	if len(msgs) == 0 {
		return ""
	}
	var sb strings.Builder
	for _, raw := range msgs {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if role, _ := m["role"].(string); role != "user" {
			continue
		}
		s := stripInjectedBlocks(messageText(m["content"]))
		if s == "" {
			continue
		}
		sb.WriteString(s)
		sb.WriteByte('\n')
	}
	return sb.String()
}

// messageText 把 content（字符串或分块数组）摊成纯文本
//
// 分块数组是 OpenAI 的多模态格式：图片块直接跳过（图片检测不在本规则表
// 能力范围内，硬扫 base64 只会误报）。
func messageText(content any) string {
	switch v := content.(type) {
	case string:
		return v
	case []any:
		var sb strings.Builder
		for _, part := range v {
			pm, ok := part.(map[string]any)
			if !ok {
				continue
			}
			if t, ok := pm["text"].(string); ok {
				sb.WriteString(t)
				sb.WriteByte('\n')
			}
		}
		return sb.String()
	case nil:
		return ""
	default:
		return ""
	}
}
