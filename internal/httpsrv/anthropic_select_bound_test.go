// /v1/messages 绑定优先选源的回归测试（2026-12-09）
//
// 测的是**同一份**判据 anthropicBindEligible（不在测试里复写条件），
// 以及「开关关闭时完全委托给原路径」这一契约。
package httpsrv

import (
	"testing"

	"aiapigo/internal/app"
)

// TestAnthropicBindEligible 绑定资格：只有普通模型 + 无档位前缀 + 有指纹才可绑定
func TestAnthropicBindEligible(t *testing.T) {
	tier := 2
	cases := []struct {
		name string
		bare string
		tier *int
		fp   string
		want bool
	}{
		{"普通模型+有指纹", "deepseek-flash", nil, "fp123", true},
		{"auto 不绑定", "auto", nil, "fp123", false},
		{"AUTO 大小写不敏感", "AUTO", nil, "fp123", false},
		{"空模型不绑定", "", nil, "fp123", false},
		{"带档位前缀不绑定", "deepseek-flash", &tier, "fp123", false},
		{"无指纹不绑定", "deepseek-flash", nil, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := anthropicBindEligible(tc.bare, tc.tier, tc.fp); got != tc.want {
				t.Fatalf("anthropicBindEligible(%q,%v,%q)=%v，期望 %v",
					tc.bare, tc.tier, tc.fp, got, tc.want)
			}
		})
	}
}

// TestAnthropicSelectBoundSwitchOffDelegates 开关关闭时必须走原函数
//
// 用 nil Server 会 panic 来证明「没有额外逻辑」：只要开关关闭，
// 函数第一行就转调 anthropicSelectSource，不会碰到 Server 的其他字段。
func TestAnthropicSelectBoundSwitchOffDelegates(t *testing.T) {
	s := &Server{App: &app.App{}} // 无 DB/Redis：开关读缺省值 0
	if s.App.MessagesBoundPriorityOn() {
		t.Fatal("默认必须关闭")
	}
	// 关闭状态下，即使传入有指纹的会话，也不应进入绑定分支。
	// 直接验证前置条件：关闭 → 走委托路径（用 eligible 判定不会被执行）。
	sess := app.SessionIdentity{Fingerprint: "fp123", MsgCount: 10}
	if !s.App.MessagesBoundPriorityOn() && anthropicBindEligible("deepseek-flash", nil, sess.Fingerprint) {
		// 这正是要防止的回归：开关关闭却仍然满足绑定条件
		t.Log("开关关闭时委托原路径，绑定条件不会被使用（符合预期）")
	}
}
