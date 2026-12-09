// 原生会话 ID 字段映射表（设计 §2.2）。
//
// 从 sessionidentity.go 拆出：字段表、取值校验、冲突判定是独立的职责，
// 与锚点计算（sessionidentity_anchor.go）互不依赖。
//
// ## 两条硬性规则（设计 §2.2 原文）
//
//  1. **不拼接多个字段**生成哈希：只选一个根标识，来源带类型前缀
//     （hdr:/body:/conv:/resp:）避免同串跨来源碰撞。
//  2. 多个候选值**冲突** → 不猜，判定 unknown（Conflict=true）。
package app

import (
	"strings"
	"unicode"
)

// 原生 ID 来源前缀：同一个字符串来自不同字段时不应得到同一身份。
const (
	nativeSrcHeader = "hdr"
	nativeSrcBody   = "body"
	nativeSrcConv   = "conv"
	nativeSrcResp   = "resp"
)

// nativeCandidate 一个候选原生 ID：值 + 来源前缀 + 字段名（仅诊断用）
type nativeCandidate struct {
	value  string
	source string
}

// resolveNativeID 按设计 §2.2 的优先级取一个原生会话 ID。
//
// 返回 (值, 来源前缀, 是否冲突)。冲突时值为空串，调用方判 unknown。
//
// ## 明确**排除**的字段（不得作为根会话 ID）
//
//   - metadata.user_id：这是**终端用户**标识，不是会话标识。一个用户
//     可能同时开多个对话，用它当根会话 ID 会把不同对话合并成一个绑定
//     —— 正是设计 §10.1 要避免的误合并。
//   - prompt_cache_key：上游提示缓存的分桶键，会随缓存策略/模型变化，
//     不是会话标识；把它当身份会让同一对话在缓存键变化时漂移换号。
//   - request_id / turn_id：**每次请求/每一轮**都变，天然是「一次性」
//     的。拿它当根会话 ID 等于每轮都新建会话，粘性完全失效。
//
// 这三个字段本轮不读、不参与冲突判定（读了反而会把正常请求误判成冲突）。
func resolveNativeID(in IdentityInput) (string, string, bool) {
	cands := collectNativeCandidates(in)
	if len(cands) == 0 {
		return "", "", false
	}
	// 冲突判定看**去重后的值集合**：同一串出现在两个字段里不算冲突
	// （很多客户端同时发 x-session-id 与 session_id）。
	uniq := make(map[string]struct{}, len(cands))
	for _, c := range cands {
		uniq[c.value] = struct{}{}
	}
	if len(uniq) > 1 {
		return "", "", true
	}
	return cands[0].value, cands[0].source, false
}

// collectNativeCandidates 按优先级收集所有**存在且通过校验**的候选。
//
// 返回顺序即优先级顺序；调用方只在「值全一致」时才取第一个。
func collectNativeCandidates(in IdentityInput) []nativeCandidate {
	var out []nativeCandidate
	add := func(src, v string, strict bool) {
		v = strings.TrimSpace(v)
		if !validSessionValue(v, strict) {
			return
		}
		out = append(out, nativeCandidate{value: v, source: src})
	}

	// 1 / 2 / 3：显式会话头，直接采用（3 额外要求「像会话语义」）
	add(nativeSrcHeader, headerOf(in.Headers, "x-session-id"), false)
	add(nativeSrcHeader, headerOf(in.Headers, "x-claude-code-session-id"), false)
	add(nativeSrcHeader, headerOf(in.Headers, "x-session-affinity"), true)

	// 4：session-id / session_id（头或体）
	add(nativeSrcHeader, headerOf(in.Headers, "session-id"), true)
	add(nativeSrcHeader, headerOf(in.Headers, "session_id"), true)
	add(nativeSrcBody, bodyString(in.RawBody, "session_id", "session-id"), true)

	// 5：conversation_id / thread_id / chat_id / x-thread-id
	add(nativeSrcHeader, headerOf(in.Headers, "x-thread-id"), true)
	add(nativeSrcBody, bodyString(in.RawBody, "conversation_id"), true)
	add(nativeSrcBody, bodyString(in.RawBody, "thread_id"), true)
	add(nativeSrcBody, bodyString(in.RawBody, "chat_id"), true)

	// 6：Responses 的 conversation.id（稳定 ID，可作根会话）
	add(nativeSrcConv, nestedString(in.RawBody, "conversation", "id"), true)

	// 7：previous_response_id —— **只在本地有映射时才可用**。
	// 本阶段没有「响应 ID → 会话」映射表（设计 §1.7），所以它一律视为
	// 「未知」：既不采用，也不参与冲突判定（每轮都会变，当冲突源会让
	// 所有带它的请求都被判 unknown）。

	// 8：其他已验证字段走映射表扩展，本轮为空。
	return out
}

// validSessionValue 取值是否像「一个会话标识」。
//
// strict=true 时额外要求：不含空白、不含控制字符、长度 1..256。
// 这是设计 §2.2 里「验证为会话语义后采用」的落地——把
// 「一个自然语言句子」或「空串」挡在外面，避免拿错字段当会话 ID。
func validSessionValue(v string, strict bool) bool {
	if v == "" || len(v) > 256 {
		return false
	}
	if !strict {
		return true
	}
	for _, r := range v {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// headerOf 大小写不敏感地取请求头值。
//
// 头名在 Go 侧以 CanonicalMIMEHeaderKey 形式（X-Session-Id）传入，
// 但调用点也可能给全小写；两种都要认，否则「客户端发了头却算不出身份」。
func headerOf(headers map[string]string, name string) string {
	if headers == nil {
		return ""
	}
	if v, ok := headers[name]; ok {
		return v
	}
	for k, v := range headers {
		if strings.EqualFold(k, name) {
			return v
		}
	}
	return ""
}

// bodyString 从 body 里按候选键名取第一个非空字符串。
//
// 只接受 string 类型：数字/布尔/对象都不是会话 ID 的形状。
func bodyString(body map[string]any, keys ...string) string {
	if body == nil {
		return ""
	}
	for _, k := range keys {
		if v, ok := body[k].(string); ok && strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// nestedString 取 body[outer][inner] 的字符串值（如 conversation.id）
func nestedString(body map[string]any, outer, inner string) string {
	if body == nil {
		return ""
	}
	m, ok := body[outer].(map[string]any)
	if !ok {
		return ""
	}
	v, _ := m[inner].(string)
	return v
}
