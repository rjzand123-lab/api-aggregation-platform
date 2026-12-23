// 统一会话身份解析器（v2 纯计算层）的行为契约测试。
//
// 对应设计 §9 验收矩阵里与「身份计算」相关的条目：4（System 动态注入不漂移）、
// 5（Developer 变化按规则区分）、6（历史增加身份不变）、11（同输入同身份）、
// A（识别失败不得导致请求失败）。
//
// 全部用 SiteKey 注入密钥：生产密钥来自 .keys/enc.key，测试不该依赖站点
// 文件是否可读（root 跑测试时反而读不到 600 的密钥）。
package app

import (
	"reflect"
	"testing"
)

// testSiteKey 测试用站点根密钥（32 字节，形状与 encKey() 一致）
func testSiteKey() []byte {
	k := make([]byte, 32)
	for i := range k {
		k[i] = byte(i*7 + 1)
	}
	return k
}

// msgOf 构造一条消息
func msgOf(role string, content any) map[string]any {
	return map[string]any{"role": role, "content": content}
}

// baseMsgs 一个典型 agent 首轮：两段 system + 一条 user
func baseMsgs() []any {
	return []any{
		msgOf("system", "你是编码助手。"),
		msgOf("system", "规则：不要重构无关代码。"),
		msgOf("user", "把 sessionidentity 的测试补齐"),
	}
}

// resolve 用测试密钥解析（headers/chatBody 可为 nil）
func resolve(headers map[string]string, chat []any, raw map[string]any) IdentityResult {
	return ResolveSessionIdentity(IdentityInput{
		Endpoint:    "chat",
		Headers:     headers,
		RawBody:     raw,
		ChatBody:    map[string]any{"messages": chat},
		ClientKeyID: 42,
		SiteKey:     testSiteKey(),
	})
}

// TestSessionIdentityStableOnRepeat 同一请求重复计算结果稳定
func TestSessionIdentityStableOnRepeat(t *testing.T) {
	first := resolve(nil, baseMsgs(), nil)
	if first.Type != identityTypeAnchor {
		t.Fatalf("type = %q, want anchor", first.Type)
	}
	if first.Identity == "" {
		t.Fatal("identity 为空")
	}
	for i := 0; i < 20; i++ {
		again := resolve(nil, baseMsgs(), nil)
		if !reflect.DeepEqual(first, again) {
			t.Fatalf("第 %d 次结果不稳定: %+v != %+v", i, first, again)
		}
	}
}

// TestSessionIdentityAnchorSurvivesAppend 追加 user/assistant 时锚点不变
func TestSessionIdentityAnchorSurvivesAppend(t *testing.T) {
	base := resolve(nil, baseMsgs(), nil)
	if base.Type != identityTypeAnchor {
		t.Fatalf("type = %q, want anchor", base.Type)
	}

	msgs := baseMsgs()
	msgs = append(msgs,
		msgOf("assistant", "好的，我先看代码。"),
		msgOf("user", "顺便把文档也看一下"),
		msgOf("assistant", []any{
			map[string]any{"type": "text", "text": "已看完。"},
			// tool_calls 不得参与锚点（每轮参数都不同）
			map[string]any{"type": "tool_use", "name": "read", "input": map[string]any{"path": "a.go"}},
		}),
	)
	next := resolve(nil, msgs, nil)

	if next.Identity != base.Identity {
		t.Fatalf("追加消息后身份漂移: %q -> %q", base.Identity, next.Identity)
	}
	if next.MsgCount != 6 {
		t.Fatalf("MsgCount = %d, want 6", next.MsgCount)
	}
	// 历史特征应当随历史增长而变化（本轮只计算）
	if next.HistoryHMAC == "" || next.TailHMAC == "" {
		t.Fatal("历史特征应非空")
	}
}

// TestSessionIdentityAnchorIgnoresInjectedSystem 中途插入 system-reminder 锚点不变
// （与 v1 的关键差异：v1 累积全部 system，注入即漂移）
func TestSessionIdentityAnchorIgnoresInjectedSystem(t *testing.T) {
	base := resolve(nil, baseMsgs(), nil)

	msgs := baseMsgs()
	msgs = append(msgs,
		msgOf("assistant", "继续。"),
		msgOf("system", "<system-reminder>当前时间 12:00</system-reminder>"),
		msgOf("system", "<system-reminder>可用工具清单已更新</system-reminder>"),
		msgOf("user", "再看一下"),
	)
	next := resolve(nil, msgs, nil)

	if next.Identity != base.Identity {
		t.Fatalf("注入 system 后锚点漂移: %q -> %q", base.Identity, next.Identity)
	}
}

// TestSessionIdentityDifferentDeveloper 两条不同 developer 锚点不同
func TestSessionIdentityDifferentDeveloper(t *testing.T) {
	a := []any{
		msgOf("system", "你是助手。"),
		msgOf("developer", "回答必须带引用。"),
		msgOf("user", "解释一下这个函数"),
	}
	b := []any{
		msgOf("system", "你是助手。"),
		msgOf("developer", "回答必须用英文。"),
		msgOf("user", "解释一下这个函数"),
	}
	ra, rb := resolve(nil, a, nil), resolve(nil, b, nil)
	if ra.Type != identityTypeAnchor || rb.Type != identityTypeAnchor {
		t.Fatalf("type = %q/%q, want anchor", ra.Type, rb.Type)
	}
	if ra.Identity == rb.Identity {
		t.Fatal("developer 不同但锚点相同")
	}
}

// TestSessionIdentityNativeHeader 两个不同原生 header 得到不同身份
func TestSessionIdentityNativeHeader(t *testing.T) {
	a := resolve(map[string]string{"X-Session-Id": "sess-aaa"}, baseMsgs(), nil)
	b := resolve(map[string]string{"X-Session-Id": "sess-bbb"}, baseMsgs(), nil)

	if a.Type != identityTypeNative || b.Type != identityTypeNative {
		t.Fatalf("type = %q/%q, want native", a.Type, b.Type)
	}
	if a.Identity == b.Identity {
		t.Fatal("不同原生 header 得到相同身份")
	}
	if a.RootSession != a.Identity {
		t.Fatal("RootSession 应等于 Identity")
	}
	// 原生 ID 优先于锚点：同 header 但内容不同，身份仍相同
	c := resolve(map[string]string{"X-Session-Id": "sess-aaa"}, []any{msgOf("user", "完全不同的一段话")}, nil)
	if c.Identity != a.Identity {
		t.Fatal("原生 ID 应优先于内容锚点")
	}
	// 大小写不同的头名必须认得出（Go 侧是 Canonical 形式，调用点可能给小写）
	d := resolve(map[string]string{"x-session-id": "sess-aaa"}, baseMsgs(), nil)
	if d.Identity != a.Identity {
		t.Fatal("头名大小写不敏感")
	}
}

// TestSessionIdentityConflict 冲突字段 → Conflict=true 且 AllowInherit=false
func TestSessionIdentityConflict(t *testing.T) {
	r := resolve(map[string]string{
		"X-Session-Id":             "sess-aaa",
		"X-Claude-Code-Session-Id": "sess-bbb",
	}, baseMsgs(), nil)

	if !r.Conflict {
		t.Fatal("Conflict 应为 true")
	}
	if r.AllowInherit {
		t.Fatal("冲突时 AllowInherit 必须为 false")
	}
	if r.Type != identityTypeNone {
		t.Fatalf("冲突时 Type = %q, want none", r.Type)
	}
	if r.Identity != "" {
		t.Fatal("冲突时不应给出身份")
	}

	// 同一串出现在两个字段里不算冲突
	same := resolve(map[string]string{
		"X-Session-Id":             "sess-aaa",
		"X-Claude-Code-Session-Id": "sess-aaa",
	}, baseMsgs(), nil)
	if same.Conflict {
		t.Fatal("同值不应判冲突")
	}
	if same.Type != identityTypeNative {
		t.Fatalf("type = %q, want native", same.Type)
	}
}

// TestSessionIdentityBadInput 空 body / messages 非数组 / content 类型异常
// 硬约束 A：识别失败**不得**导致请求失败 → 断言「不 panic + 不继承」。
func TestSessionIdentityBadInput(t *testing.T) {
	cases := []struct {
		name string
		in   IdentityInput
	}{
		{"空输入", IdentityInput{SiteKey: testSiteKey()}},
		{"body 全空", IdentityInput{SiteKey: testSiteKey(), ChatBody: map[string]any{}, RawBody: map[string]any{}}},
		{"messages 是字符串", IdentityInput{SiteKey: testSiteKey(), ChatBody: map[string]any{"messages": "not-an-array"}}},
		{"messages 是数字", IdentityInput{SiteKey: testSiteKey(), ChatBody: map[string]any{"messages": 42}}},
		{"messages 元素不是对象", IdentityInput{SiteKey: testSiteKey(), ChatBody: map[string]any{"messages": []any{"a", 1, nil, true}}}},
		{"content 是数字", IdentityInput{SiteKey: testSiteKey(), ChatBody: map[string]any{"messages": []any{msgOf("user", 123)}}}},
		{"content 是对象", IdentityInput{SiteKey: testSiteKey(), ChatBody: map[string]any{"messages": []any{msgOf("user", map[string]any{"text": 1})}}}},
		{"content 数组里是字符串", IdentityInput{SiteKey: testSiteKey(), ChatBody: map[string]any{"messages": []any{msgOf("user", []any{"x", nil, 3})}}}},
		{"role 不是字符串", IdentityInput{SiteKey: testSiteKey(), ChatBody: map[string]any{"messages": []any{map[string]any{"role": 9, "content": "x"}}}}},
		{"conversation 不是对象", IdentityInput{SiteKey: testSiteKey(), RawBody: map[string]any{"conversation": "abc"}}},
		{"密钥不可用", IdentityInput{SiteKey: []byte{}, ChatBody: map[string]any{"messages": baseMsgs()}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			defer func() {
				if p := recover(); p != nil {
					t.Fatalf("panic: %v", p)
				}
			}()
			r := ResolveSessionIdentity(c.in)
			if r.AllowInherit {
				t.Fatal("异常输入不得 AllowInherit")
			}
			if r.Continuity != identityContinuityUnknown {
				t.Fatalf("Continuity = %q, want unknown", r.Continuity)
			}
			if c.name == "密钥不可用" {
				if r.Type != identityTypeNone {
					t.Fatalf("密钥不可用时 Type = %q, want none", r.Type)
				}
			}
		})
	}
}
