// 注册表派生函数与别名查找用例。
package proto

import (
	"strings"
	"testing"
)

func TestRegistryLookup(t *testing.T) {
	// 规范名、大小写、首尾空白都应能查到；别名大小写不敏感
	cases := []struct {
		name string
		want bool
	}{
		{"openai", true},
		{"OpenAI", true},
		{"  QWEN-CODE \n", true},
		{"kiro", true},
		{"openai-chat", true},
		{"anthropic-messages", true},
		{"does-not-exist", false},
		{"", false},
	}
	for _, c := range cases {
		d, ok := Lookup(c.name)
		if ok != c.want {
			t.Fatalf("Lookup(%q) ok=%v want %v", c.name, ok, c.want)
		}
		if ok && d.Name == "" {
			t.Fatalf("Lookup(%q) 返回空 Name", c.name)
		}
	}
	// Lookup 返回副本：改动不得影响注册表
	d, ok := Lookup("openai-chat")
	if !ok {
		t.Fatal("Lookup(openai-chat) 失败")
	}
	d.Capability.Stream = false
	d.Aliases = append(d.Aliases, "mutated")
	again, _ := Lookup("openai-chat")
	if !again.Capability.Stream {
		t.Fatal("Lookup 返回值被外部改动污染了注册表")
	}
}

func TestRelayProtocolsDerived(t *testing.T) {
	got := RelayProtocols()
	want := []string{"trae", "kiro", "workbuddy", "gemini-cli", "qoder", "qwen-code", "iflow", "doubao"}
	for _, p := range want {
		if !got[p] {
			t.Fatalf("RelayProtocols 缺少 %s: %v", p, got)
		}
	}
	if len(got) != len(want) {
		t.Fatalf("RelayProtocols 数量=%d 期望 %d: %v", len(got), len(want), got)
	}
	// 非反代协议不在集合内
	for _, p := range []string{"openai", "anthropic", "alipay", "openai-chat"} {
		if got[p] {
			t.Fatalf("非反代协议 %s 出现在 RelayProtocols", p)
		}
	}
}

func TestRelayAccountProtocolsDerived(t *testing.T) {
	got := RelayAccountProtocols()
	want := []string{"trae", "workbuddy", "qoder", "doubao"}
	if len(got) != len(want) {
		t.Fatalf("RelayAccountProtocols=%v 期望 %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("RelayAccountProtocols 顺序=%v 期望 %v", got, want)
		}
	}
}

func TestKiroResponseSideUnsupported(t *testing.T) {
	if !ResponseSideUnsupported("kiro") {
		t.Fatal("kiro 应报告 ResponseSideUnsupported")
	}
	if !ResponseSideUnsupported("KIRO") {
		t.Fatal("ResponseSideUnsupported 应大小写不敏感")
	}
	for _, p := range []string{"openai", "anthropic", "trae", "gemini-cli", "openai-chat", "unknown-proto", ""} {
		if ResponseSideUnsupported(p) {
			t.Fatalf("%q 不应报告 ResponseSideUnsupported", p)
		}
	}
}

func TestDuplicateRegisterPanics(t *testing.T) {
	// 先用一个隔离名字注册，再重复注册触发 panic；不改动既有协议
	const name = "dup-test-proto"
	Register(ProtocolDesc{Name: name})
	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("重复注册同名协议应 panic")
		}
		if !strings.Contains(r.(string), name) {
			t.Fatalf("panic 文案应包含协议名: %v", r)
		}
	}()
	Register(ProtocolDesc{Name: name})
}

func TestAllReturnsCopyAndRegisterStillWorks(t *testing.T) {
	all := All()
	if len(all) < 14 {
		t.Fatalf("内置协议数量偏少: %d", len(all))
	}
	all[0].Name = "mutated"
	again := All()
	if again[0].Name == "mutated" {
		t.Fatal("All 返回的切片直接引用了注册表")
	}
}
