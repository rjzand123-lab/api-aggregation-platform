// 本文件由 workbuddy.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"strings"
)

// WorkBuddyHeaders 构造 WorkBuddy 上游请求头
func (a *App) WorkBuddyHeaders(cred *WorkBuddyCred, upstreamKey string) []HeaderKV {
	token := ""
	uid := ""
	domain := ""
	enterprise := ""
	if cred != nil {
		token = cred.AccessToken
		uid = cred.UID
		domain = cred.Domain
		enterprise = cred.EnterpriseID
	}
	if token == "" {
		token = strings.TrimSpace(upstreamKey)
	}
	origin := WorkBuddyOrigin(domain)

	headers := []HeaderKV{
		{"Accept", "application/json, text/plain, */*"},
		{"Accept-Language", workbuddyAcceptLanguage(domain)},
		{"Content-Type", "application/json"},
		{"X-Requested-With", "XMLHttpRequest"},
		{"Origin", origin},
		{"Referer", origin + "/"},
		{"User-Agent", workbuddyClientUA},
		{"Authorization", "Bearer " + token},
	}
	headers = append(headers, workbuddyAttributionHeaders(workbuddyClientVersion)...)
	headers = append(headers,
		HeaderKV{"x-codebuddy-request", "1"},
		HeaderKV{"X-Agent-Intent", "craft"},
		HeaderKV{"X-Agent-Purpose", "conversation"},
	)

	// 设备身份：按 uid 派生本账号专属的机器/会话 ID；整组发或整组不发
	if machine, session := a.relayDeviceWorkBuddy(uid); machine != "" && session != "" {
		headers = append(headers,
			HeaderKV{"X-Machine-ID", machine},
			HeaderKV{"X-Session-ID", session})
	}
	// 真实设备 token（可选）：有则带上，与派生 id 并存
	if tok := relayDeviceToken(); tok != "" {
		headers = append(headers, HeaderKV{"X-Device-Token", tok})
	}

	// uid / enterprise / domain 缺失时按官方约定发 X-No-* 标记，而不是留空
	if uid != "" {
		headers = append(headers, HeaderKV{"X-User-Id", uid})
	} else {
		headers = append(headers, HeaderKV{"X-No-User-Id", "1"})
	}
	if enterprise != "" {
		headers = append(headers, HeaderKV{"X-Enterprise-Id", enterprise})
	} else {
		headers = append(headers, HeaderKV{"X-No-Enterprise-Id", "1"})
	}
	if domain != "" {
		headers = append(headers, HeaderKV{"X-Domain", domain})
	} else {
		headers = append(headers, HeaderKV{"X-No-Department-Info", "1"})
	}

	// 会话头：国区与国际版都发（插件实测：官方向两侧都发，只在国际版是硬门槛）。
	// 国区缺了不会被拒，但"只在一侧发"正是历史缺陷只在国际版暴露的原因。
	//
	// id 格式对齐官方客户端：32 位小写十六进制 UUIDv7。
	// 上游会把 X-Conversation-Message-ID 回显成 SSE 的 id、用量页也显示它，
	// 带连字符的 v4 会让同一账号在用量页上读起来像两个不同客户端。
	rootID := uuidv7()
	for _, hk := range []string{
		"X-Conversation-ID", "X-Conversation-Request-ID",
		"X-Conversation-Message-ID", "X-Root-Request-ID",
	} {
		if hk == "X-Root-Request-ID" {
			headers = append(headers, HeaderKV{hk, rootID})
			continue
		}
		headers = append(headers, HeaderKV{hk, uuidv7()})
	}
	return headers
}

// WorkBuddyPrepareBody 修正请求体以适配 WorkBuddy 上游
//
// 五处改写（与 DSH 插件 prepareChatBody 对齐）：
//  1. 强制 stream=true —— 上游只走 SSE
//  2. role=developer → system
//  3. 改写 system/assistant 里的渠道校验指纹（实测句表 + 兜底二元组，见
//     workbuddy_gatephrase.go）
//  4. tool_choice 归一化：对象形态 → 上游认识的字符串形态
//  5. 补首条 system（国区与国际版都补，与插件 ensureSystemHead 一致）
//
// 另：reasoning_effort 的取值换名见 workbuddy_effort_alias.go（xhigh → max）。
func (a *App) WorkBuddyPrepareBody(body map[string]any, domain string) map[string]any {
	out := copyMap(body)
	out["stream"] = true

	// tool_choice 与 messages 无关，先独立归一化
	workbuddyNormalizeToolChoice(out)

	// 思考档位换名：xhigh → max
	workbuddyNormalizeEffort(out)

	msgs, ok := out["messages"].([]any)
	if !ok {
		return out
	}
	// 规则表每请求取一次：内部按 settings 原文缓存编译结果，循环里不再重复解析
	gate := a.workbuddyGateTable()
	for i, m := range msgs {
		mm, ok := m.(map[string]any)
		if !ok {
			continue
		}
		role, _ := mm["role"].(string)
		if role == "developer" {
			mm["role"] = "system"
			role = "system"
		}
		// 只改上游会扫的两个 role：上游对 user / tool 的内容不做渠道校验，
		// 而那是调用方的原话，改了就是篡改用户输入。
		if role == "system" || role == "assistant" {
			mm["content"] = gate.stripContent(mm["content"])
		}
		msgs[i] = mm
	}

	// 首条必须是 system：国际版是硬门槛（400/11128），国区官方客户端也一直如此。
	// 插件 ensureSystemHead 对两侧都补，这里保持一致——只在 international 分支里补，
	// 正是历史上"缺陷只在国际版可见"的成因。
	firstRole := ""
	if len(msgs) > 0 {
		if fm, ok := msgs[0].(map[string]any); ok {
			firstRole, _ = fm["role"].(string)
		}
	}
	if strings.ToLower(strings.TrimSpace(firstRole)) != "system" {
		msgs = append([]any{map[string]any{
			"role":    "system",
			"content": "You are a helpful assistant.",
		}}, msgs...)
	}

	out["messages"] = msgs
	return out
}
