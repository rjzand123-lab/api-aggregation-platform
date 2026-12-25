// 会话 ID 归一化测试：来源优先级、清洗/截断、降级开关与「禁止首条消息/system 哈希」。
package app

import (
	"strings"
	"testing"
	"time"
)

func TestSessionIDExplicitSourcePriority(t *testing.T) {
	cases := []struct {
		name     string
		protocol string
		headers  map[string]string
		body     map[string]any
		wantID   string
		wantSrc  string
	}{
		{"client_header 优先于 body", "", map[string]string{"X-Session-Id": "h-1"}, map[string]any{"session_id": "b-1"}, "h-1", SessionSourceClientHeader},
		{"X-Conversation-Id 次之", "", map[string]string{"X-Conversation-Id": "c-1", "X-Chat-Id": "chat-1"}, nil, "c-1", SessionSourceClientHeader},
		{"X-Chat-Id 兜底", "", map[string]string{"X-Chat-Id": "chat-1"}, nil, "chat-1", SessionSourceClientHeader},
		{"网关头优先于请求体", "", map[string]string{"X-Aiapigo-Session-Id": "g-1"}, map[string]any{"session_id": "b-1"}, "g-1", SessionSourceGateway},
		{"网关头大小写不敏感", "", map[string]string{"x-gateway-session-id": "g-2"}, nil, "g-2", SessionSourceGateway},
		{"请求体 session_id", "", nil, map[string]any{"session_id": "b-1"}, "b-1", SessionSourceClientBody},
		{"请求体 conversation_id", "", nil, map[string]any{"conversation_id": "b-2"}, "b-2", SessionSourceClientBody},
		{"请求体 thread_id", "", nil, map[string]any{"thread_id": "b-3"}, "b-3", SessionSourceClientBody},
		{"嵌套 conversation.id", "", nil, map[string]any{"conversation": map[string]any{"id": "b-4"}}, "b-4", SessionSourceClientBody},
		{"Anthropic metadata.session_id", "", nil, map[string]any{"metadata": map[string]any{"session_id": "m-1"}}, "m-1", SessionSourceAnthropicMeta},
		{"Anthropic metadata.user_id 会话段", "", nil, map[string]any{"metadata": map[string]any{"user_id": "user_x_session_s-9"}}, "s-9", SessionSourceAnthropicMeta},
		{"Responses previous_response_id", "", nil, map[string]any{"previous_response_id": "resp_abc123"}, "resp_abc123", SessionSourcePrevResponse},
		{"显式 ID 优先于 previous_response_id", "", nil, map[string]any{"session_id": "b-1", "previous_response_id": "resp_abc123"}, "b-1", SessionSourceClientBody},
		{"空白显式值被忽略", "", map[string]string{"X-Session-Id": "   "}, map[string]any{"session_id": "b-5"}, "b-5", SessionSourceClientBody},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			gotID, gotSrc := NormalizeSessionID(c.protocol, c.headers, c.body, 7, "fp-abc")
			if gotID != c.wantID || gotSrc != c.wantSrc {
				t.Fatalf("得到 (%q,%q)，期望 (%q,%q)", gotID, gotSrc, c.wantID, c.wantSrc)
			}
		})
	}
}

func TestSessionIDSanitizeAndLengthLimit(t *testing.T) {
	// 冒号/换行/中文等非保留字节逐字节转义为 _XX，避免 Redis 键注入与冒号分段歧义
	cases := map[string]string{
		"  abc.DEF_1-2  ": "abc.DEF_1-2",
		"a:b":             "a_3ab",
		"a\nb":            "a_0ab",
		"中文":              "_e4_b8_ad_e6_96_87",
	}
	for raw, want := range cases {
		if got := sanitizeSessionID(raw); got != want {
			t.Fatalf("sanitizeSessionID(%q)=%q，期望 %q", raw, got, want)
		}
	}
	long := strings.Repeat("x", 500)
	got, _ := NormalizeSessionID("", map[string]string{"X-Session-Id": long}, nil, 0, "")
	if len(got) != SessionIDMaxLen {
		t.Fatalf("超长会话 ID 应截断到 %d，实际 %d", SessionIDMaxLen, len(got))
	}
	if !SessionID_OnlySafeChars(got) {
		t.Fatalf("清洗后仍有非法字符：%q", got)
	}
	if sanitizeSessionID("   ") != "" {
		t.Fatal("全空白应清洗为空")
	}
}

// SessionID_OnlySafeChars 测试辅助：确认清洗结果只含安全字节
func SessionID_OnlySafeChars(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == '_' {
			continue
		}
		if !safeSessionByte(s[i]) {
			return false
		}
	}
	return true
}

func TestSessionIDFallbackAndSwitch(t *testing.T) {
	longText := strings.Repeat("会话降级测试文本", 40) // 内容量需超过指纹阈值，否则指纹为空
	body := map[string]any{
		"system":   longText,
		"messages": []any{map[string]any{"role": "user", "content": longText}},
	}
	fp := SessionFingerprint(nil, body)
	if fp == "" {
		t.Fatal("测试样本 fingerprint 不应为空")
	}
	id, src := NormalizeSessionID("", nil, body, 42, fp)
	want := "fb_42_" + sanitizeSessionID(fp)
	if id != want || src != SessionSourceFallback {
		t.Fatalf("降级应为 %q / %q，实际 %q / %q", want, SessionSourceFallback, id, src)
	}
	// clientKeyID=0 时无法降级（避免跨密钥共享会话键）
	if id, _ := NormalizeSessionID("", nil, body, 0, fp); id != "" {
		t.Fatalf("clientKeyID=0 不应生成降级 ID，实际 %q", id)
	}
	// 开关关闭：无显式标识返回空
	off := &App{l1: newTTLCache()}
	off.l1.set("setting:"+SettingSessionIDFallbackEnabled, "0", time.Minute)
	if id, src := off.NormalizeSessionIDFor("", nil, body, 42, fp); id != "" || src != "" {
		t.Fatalf("开关关闭时不应降级，实际 %q / %q", id, src)
	}
	// 开关关闭但显式标识存在：照常返回
	if id, src := off.NormalizeSessionIDFor("", map[string]string{"X-Session-Id": "explicit"}, body, 42, fp); id != "explicit" || src != SessionSourceClientHeader {
		t.Fatalf("显式标识应不受降级开关影响，实际 %q / %q", id, src)
	}
	// 默认开关打开
	if !(&App{}).SessionIDFallbackEnabled() {
		t.Fatal("降级开关默认应开启")
	}
}

func TestSessionIDIgnoresMessagesAndSystem(t *testing.T) {
	// 同一段 messages/system、不同显式会话头 → 必须是两个会话
	mk := func(sys string) map[string]any {
		return map[string]any{
			"system": sys,
			"messages": []any{
				map[string]any{"role": "user", "content": "同样的首条消息"},
			},
		}
	}
	b1, b2 := mk("sys"), mk("sys")
	id1, _ := NormalizeSessionID("", map[string]string{"X-Session-Id": "conv-a"}, b1, 1, "")
	id2, _ := NormalizeSessionID("", map[string]string{"X-Session-Id": "conv-b"}, b2, 1, "")
	if id1 == id2 {
		t.Fatal("不同显式会话 ID 不得被消息内容合并")
	}
	// 无显式 ID 时降级只依赖 fingerprint：消息内容变化但 fingerprint 相同 → 同一会话 ID
	same := mk("sys")
	idA, srcA := NormalizeSessionID("", nil, same, 9, "fixed-fp")
	idB, srcB := NormalizeSessionID("", nil, map[string]any{"messages": []any{map[string]any{"role": "user", "content": "完全不同"}}}, 9, "fixed-fp")
	if idA != idB || srcA != SessionSourceFallback || srcB != SessionSourceFallback {
		t.Fatalf("降级 ID 应只由 (clientKeyID,fingerprint) 决定，得到 %q/%q", idA, idB)
	}
	// 显式 ID 为空且 fingerprint 为空：不得从 messages 造会话 ID
	empty, src := NormalizeSessionID("", nil, mk("only-sys"), 9, "")
	if empty != "" || src != "" {
		t.Fatalf("无任何标识时应返回空（禁止从 messages/system 生成），实际 %q / %q", empty, src)
	}
}

func TestSessionIDSourceLabels(t *testing.T) {
	all := []string{SessionSourceClientHeader, SessionSourceGateway, SessionSourceClientBody,
		SessionSourceAnthropicMeta, SessionSourcePrevResponse, SessionSourceFallback}
	seen := map[string]bool{}
	for _, s := range all {
		label := SessionIDSourceLabel(s)
		if label == "" || label == "未知来源" {
			t.Fatalf("来源 %q 缺少中文文案", s)
		}
		if seen[label] {
			t.Fatalf("来源文案重复：%q", label)
		}
		seen[label] = true
	}
	if SessionIDSourceLabel("unknown-x") != "未知来源" {
		t.Fatal("未知来源应返回「未知来源」")
	}
}
