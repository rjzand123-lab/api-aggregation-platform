// 403 冷却策略的回归测试。
//
// 背景（2026-11-22）：源「麦块」#75 的 base_url 迁移后返回 403
// 「免费会员需要先验证 QQ 才能调用模型」。旧逻辑把所有 401/403 一律按
// 「凭据失效」冷却 1800 秒（30 分钟）。而 deepseek-flash 只有 5 个源兜底，
// 砍掉一个就少 20% 容量，期间更容易 503 —— 且换 Key 根本解决不了「账号未验证」。
package app

import "testing"

func TestIsAccountVerification403(t *testing.T) {
	cases := []struct {
		name string
		body string
		want bool
	}{
		{"麦块真实原文", `{"error":{"message":"免费会员需要先验证 QQ 才能调用模型：请登录控制台（minekuai.cn），在「概览」页点「QQ 未验证」"}}`, true},
		{"未验证QQ紧凑", `{"error":{"message":"QQ未验证，请先完成验证"}}`, true},
		{"未实名", `{"error":"账号未实名，请完成实名认证"}`, true},
		{"请先激活", `{"error":"请先激活账号后再调用"}`, true},
		{"额度用尽", `{"error":"额度已用尽，请充值"}`, true},
		{"真凭据失效", `{"error":{"message":"Invalid API key provided"}}`, false},
		{"真凭据失效中文", `{"error":"API Key 无效或已被撤销"}`, false},
		{"空体", ``, false},
		{"无关键词", `{"error":"forbidden"}`, false},
	}
	for _, c := range cases {
		got := isAccountVerification403([]byte(c.body))
		if got != c.want {
			t.Errorf("%s: got %v, want %v (body=%s)", c.name, got, c.want, c.body)
		}
	}
}

// TestTruncateBytesKeepsUTF8 截断不得切碎 UTF-8 多字节字符
func TestTruncateBytesKeepsUTF8(t *testing.T) {
	// 「验证」每个汉字 3 字节；截断到 4 字节时应退回到 3 字节（完整一个汉字）
	s := []byte("验证QQ")
	got := truncateBytes(s, 4)
	if len(got) != 3 {
		t.Fatalf("截断到 4 字节应退回到 3（完整汉字边界），实际 %d 字节: %q", len(got), got)
	}
	if string(got) != "验" {
		t.Fatalf("截断结果应为「验」，实际 %q", got)
	}
}
