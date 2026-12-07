// 会话指纹：把「同一段对话」的不同请求认成同一个会话。
//
// 从 sessionbind.go 拆出（原文件超 200 行硬上限）。
//
// 指纹是会话粘性的地基：认错了会直接导致「新对话用着旧账号」或
// 「同一对话每轮换账号」，前者用户可见（串号），后者触发上游风控。
//
// 内容指纹部分见 sessionfingerprint_content.go。
package app

import (
	"crypto/sha256"
	"encoding/hex"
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
//  3. **对话内容指纹**：system + 首条 user（+ 首条 assistant 若有）
//     —— 不需要客户端配合，对「同一段对话」的判定已经足够准确
//
// 返回空串表示无法识别会话（例如完全没有 messages 的探测请求）——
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
	// ③ 内容指纹
	return contentFingerprint(body)
}

// hashStr sha256 → 前 32 位十六进制（够用且键短）
func hashStr(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:16])
}
