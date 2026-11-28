// 会话指纹：把「同一段对话」的不同请求认成同一个会话。
//
// 从 sessionbind.go 拆出（原文件超 200 行硬上限）。
//
// 指纹是会话粘性的地基：认错了会直接导致「新对话用着旧账号」或
// 「同一对话每轮换账号」，前者用户可见（串号），后者触发上游风控。
//
// 2026-11-28 补充「代理归并」：主代理派发子代理时，子代理**必须**归并到
// 主代理的账号上，不能各自散开（见 SessionFingerprint 的说明）。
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
// 取四种来源，按可靠性排序：
//
//  1. **代理层级头**（X-Parent-Session-Id / X-Agent-Id）——主代理派发子代理时用
//  2. 客户端显式会话头（X-Session-Id / X-Conversation-Id / X-Chat-Id）
//  3. 请求体里的 conversation_id / session_id / chat_id 字段（少数 SDK 带）
//  4. **对话内容指纹**：system + 首条 user + 首条 assistant 的哈希
//
// 第 1 条是 2026-11-28 新增，解决「子代理各自散开 = 主动暴露风控特征」：
//
//	反代渠道的上游本来就不允许第三方接入，风控识别的是「同一设备短时间内
//	多个账号交替活跃」。主代理派发 5 个子代理时，如果 5 个子代理各自挑一个
//	不同的账号，从上游看就是「一台机器上 5 个账号同时在线」——这比「5 个
//	子代理挤在一个账号上」危险得多。后者只是额度消耗快，前者是账号被封。
//
//	所以归并方向是「子代理 → 主代理」：
//	  子代理带 X-Parent-Session-Id → 直接用它，与主代理共用同一指纹
//	  子代理只带 X-Agent-Id       → 归并到它的前缀（去掉末段实例号）
//	  都没有                      → 退回内容指纹
//
// 返回空串表示无法识别会话（例如单条无内容的探测请求）——
// 此时不做绑定，行为退回改造前（随机轮换）。
func SessionFingerprint(headers map[string]string, body map[string]any) string {
	// ① 代理层级头（最高优先级）
	//
	// 必须排在显式会话头之前：子代理可能同时带着自己的 X-Session-Id
	// （每个子代理一个），若先认它就会各自散开，正好是我们要避免的。
	if fp := agentFingerprint(headers); fp != "" {
		return fp
	}
	// ② 显式会话头
	for _, k := range []string{"X-Session-Id", "X-Conversation-Id", "X-Chat-Id"} {
		if v := strings.TrimSpace(headers[k]); v != "" {
			return hashStr("h:" + v)
		}
	}
	// ③ 请求体里的会话字段
	for _, k := range []string{"conversation_id", "session_id", "chat_id"} {
		if v, ok := body[k].(string); ok {
			if s := strings.TrimSpace(v); s != "" {
				return hashStr("b:" + s)
			}
		}
	}
	// ④ 内容指纹
	return contentFingerprint(body)
}

// agentFingerprint 从代理层级头推导「归并后」的指纹
//
// 归并规则（按可靠性排序）：
//
//	X-Parent-Session-Id 存在  → 用它。这是子代理显式声明的父会话，
//	                            最可靠：无论派发多少个子代理、各自身份如何，
//	                            都归并到同一个父会话。
//	X-Agent-Id 存在           → 取「去掉末段」的前缀做归并键。
//	                            约定形如 "main-abc/sub-1"、"main-abc/sub-2"，
//	                            去掉末段都得到 "main-abc" → 同一父会话。
//	                            不带分隔符时原样使用（无法归并，至少稳定）。
//	X-Agent-Role=sub 但没给归属 → 不在这里处理，交给内容指纹：
//	                            宁可退回内容判定，也不要凭空造一个键。
//
// 返回空串表示没有代理层级信息（普通客户端）。
func agentFingerprint(headers map[string]string) string {
	if parent := strings.TrimSpace(headers["X-Parent-Session-Id"]); parent != "" {
		return hashStr("p:" + parent)
	}
	agent := strings.TrimSpace(headers["X-Agent-Id"])
	if agent == "" {
		return ""
	}
	// 去掉末段实例号，归并到父会话
	//
	// 分隔符同时认 "/" 与 "#"：不同框架的写法不同，两种都很常见。
	// 取**最后一个**分隔符之前的部分：多层嵌套（main/sub1/leaf）也能一路归并到 main。
	base := agent
	for _, sep := range []string{"/", "#"} {
		if i := strings.LastIndex(base, sep); i > 0 {
			base = base[:i]
		}
	}
	if strings.TrimSpace(base) == "" {
		base = agent
	}
	return hashStr("a:" + base)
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
