// 思考档位被吞的回归测试（2026-12-15 线上：选低档仍深度思考）。
// 修复前 thinking.type 分支直接 return，丢掉同请求的 reasoning_effort，
// 下游按「未指定」补 high，客户端要 low 却收到 high。
package app

import "testing"

func TestParseIntentKeepsEffortAlongsideThinkingType(t *testing.T) {
	// 线上真实请求：开关 + 强度同时表达
	it := ParseClientIntent(map[string]any{
		"thinking":         map[string]any{"type": "enabled"},
		"reasoning_effort": "low",
	})
	if it.Want != ThinkOn || it.Effort != EffortLow {
		t.Fatalf("要 low 的请求不得丢掉档位：Want=%v Effort=%q Source=%q",
			it.Want, it.Effort, it.Source)
	}

	// reasoning.effort 嵌套写法同样要带上
	it = ParseClientIntent(map[string]any{
		"thinking":  map[string]any{"type": "enabled"},
		"reasoning": map[string]any{"effort": "high"},
	})
	if it.Want != ThinkOn || it.Effort != EffortHigh {
		t.Fatalf("嵌套 reasoning.effort 也应被采纳：Effort=%q", it.Effort)
	}

	// 关闭仍以开关为准：thinking.type=disabled 压过任何强度写法
	it = ParseClientIntent(map[string]any{
		"thinking":         map[string]any{"type": "disabled"},
		"reasoning_effort": "high",
	})
	if it.Want != ThinkOff {
		t.Fatalf("disabled 必须优先，得到 Want=%v", it.Want)
	}
}

// 渲染侧：thinking_object 形态必须把强度另写进 reasoning_effort（不含 medium 兜底）
func TestThinkingRenderKeepsRequestedLevel(t *testing.T) {
	it := ParseClientIntent(map[string]any{
		"thinking":         map[string]any{"type": "enabled"},
		"reasoning_effort": "low",
	})
	out := map[string]any{}
	if !(thinkingCodec{}).Render(out, it, string(FormThinkingObject)) {
		t.Fatal("thinking_object 渲染失败")
	}
	if out["reasoning_effort"] != "low" {
		t.Fatalf("渲染后应为 low，实际 %v（整包 %v）", out["reasoning_effort"], out)
	}
}