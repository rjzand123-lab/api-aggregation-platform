// 本文件由 kiro_upstream.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// KiroBuildRequest 构造 Kiro 上游请求
func (a *App) KiroBuildRequest(src map[string]any, cred *KiroCred, body map[string]any, stream bool) (*UpstreamRequest, error) {
	if cred.AccessToken == "" {
		return nil, fmt.Errorf("Kiro 渠道凭据不可用：缺少 accessToken，请重新做设备码登录")
	}
	if cred.ProfileArn == "" {
		return nil, fmt.Errorf("Kiro 渠道缺少 profileArn：请重新登录，或检查 ListAvailableProfiles 是否可访问")
	}

	model := KiroMapModel(strings.TrimSpace(strOf(body, "model")))
	if model == "" {
		return nil, fmt.Errorf("缺少模型名")
	}

	split := KiroSplitMessages(messagesOf(body), model)
	payload := map[string]any{
		"conversationState": map[string]any{
			"chatTriggerType": "MANUAL",
			"currentMessage": map[string]any{
				"userInputMessage": map[string]any{
					"content": split["current"],
					"modelId": model,
					"origin":  "AI_EDITOR",
					"userInputMessageContext": map[string]any{
						"tools": KiroTools(body),
					},
				},
			},
		},
		"profileArn": cred.ProfileArn,
	}
	if history, ok := split["history"].([]any); ok && len(history) > 0 {
		payload["conversationState"].(map[string]any)["history"] = history
	}

	raw, err := encodeJSON(payload)
	if err != nil {
		return nil, err
	}
	headers := KiroUpstreamHeaders(cred)
	headers = mergeExtraHeaders(headers, strOf(src, "extra_headers"))

	return &UpstreamRequest{
		URL:     KiroEndpoint(src, cred),
		Headers: headers,
		Payload: raw,
	}, nil
}

// KiroUpstreamHeaders 上游请求头
func KiroUpstreamHeaders(c *KiroCred) []HeaderKV {
	return []HeaderKV{
		{"Authorization", "Bearer " + c.AccessToken},
		{"Content-Type", "application/x-amz-json-1.0"},
		{"Accept", "application/json"},
		{"x-amz-target", "AmazonCodeWhispererStreamingService.GenerateAssistantResponse"},
		{"x-amz-user-agent", "aws-sdk-js/1.0.34 KiroIDE-" + KiroClientVersion + "-" + KiroMachineID(c)},
		{"x-amzn-codewhisperer-optout", "true"},
		{"x-amzn-kiro-agent-mode", "vibe"},
		{"amz-sdk-invocation-id", KiroUUID4()},
		{"amz-sdk-request", "attempt=1; max=1"},
		{"User-Agent", KiroUserAgent(c)},
	}
}

// ---------------------------------------------------------------- 工具

func messagesOf(body map[string]any) []any {
	if msgs, ok := body["messages"].([]any); ok {
		return msgs
	}
	return nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// formatUUID 把 16 字节摘要格式化成 8-4-4-4-12 的 UUID 文本
//
// 2026-12-07 修复（审查 06 🟡4）：旧实现开一个 [36]byte 缓冲，只写了前 32 个
// 十六进制位（16 字节 → 32 字符），再把 4 个位置改成连字符 —— 于是：
//   - buf[32..35] 从未写入，是 4 个 0x00；这个值作为 amz-sdk-invocation-id
//     请求头发给上游，等于往 header 里塞 NUL（AWS 侧必然拒绝）；
//   - 连字符还顶掉了 4 个真实十六进制位，即便没有 NUL 也不是合法 UUID。
//
// 现在按标准形状显式拼接（与 doubao_cookie.go 的 doubaoUUID 同一写法）。
func formatUUID(b []byte) string {
	h := hex.EncodeToString(b)
	if len(h) < 32 {
		return h
	}
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

var _ = binary.BigEndian

// ---------------------------------------------------------------- 本地工具

// sha1Sum 计算 SHA1 十六进制摘要
func sha1Sum(s string) string {
	sum := sha1.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

// nowMilli 当前毫秒时间戳
func nowMilli() int64 {
	return time.Now().UnixMilli()
}

// regionRegex 返回区域名正则（缓存复用）
func regionRegex() *regexp.Regexp {
	re := regexp.MustCompile(`^[a-z]{2}-[a-z]+-\d$`)
	return re
}
