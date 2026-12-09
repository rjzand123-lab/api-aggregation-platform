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
