// 反代渠道思考档位的回归测试（2026-12-12 口径）。
//
// 这份测试钉住的是需求方的一句原话：「我明明没请求了，off 了都」——
// 改造前把「关闭」无条件翻成该源支持的最低档，客户端要关闭反而触发思考，
// 且不报任何错。口径必须由测试锁住，不能再靠注释约定。
package app

import "testing"

// TestRelayThinkEffortOff 关闭意图必须原样发关闭
func TestRelayThinkEffortOff(t *testing.T) {
	off := ThinkingIntent{Want: ThinkOff, Effort: EffortNone, Source: "reasoning_effort"}
	// 没学到「关不掉」时，learned 是零值（只读探测缓存，不读 effort_json）
	got, ok := relayThinkEffort(off, ThinkCapability{}, CompatConvertOnly)
	if !ok || got != EffortNone {
		t.Fatalf("未学到关不掉时应原样发 none，得到 %q ok=%v", got, ok)
	}
	// 明确学到「能关」时同样原样发 none
	canOff := ThinkCapability{Form: FormReasoningEffort, CanDisable: true, CanDisableKnown: true,
		Efforts: []Effort{EffortLow, EffortMedium, EffortHigh}}
	got, ok = relayThinkEffort(off, canOff, CompatConvertOnly)
	if !ok || got != EffortNone {
		t.Fatalf("能关时不得提前降级，得到 %q ok=%v", got, ok)
	}
	// CanDisable=false 但没测过（CanDisableKnown=false）同样不得降级：
	// 配置声明不是实测事实，拿它降级就是「关了还在思考」的老 bug。
	declared := ThinkCapability{Form: FormReasoningEffort, Efforts: []Effort{EffortLow, EffortMedium, EffortHigh}}
	got, ok = relayThinkEffort(off, declared, CompatEnsure)
	if !ok || got != EffortNone {
		t.Fatalf("未实测关不掉时不得降级，得到 %q ok=%v", got, ok)
	}
}

// TestRelayThinkEffortOffLearned 实测学到关不掉之后才落最低档
func TestRelayThinkEffortOffLearned(t *testing.T) {
	off := ThinkingIntent{Want: ThinkOff, Effort: EffortNone}
	learned := ThinkCapability{
		Form:            FormReasoningEffort,
		CanDisable:      false,
		CanDisableKnown: true,
		Efforts:         []Effort{EffortMedium, EffortLow, EffortHigh},
	}
	got, ok := relayThinkEffort(off, learned, CompatEnsure)
	if !ok || got != EffortLow {
		t.Fatalf("学到关不掉时应落最低档 low，得到 %q ok=%v", got, ok)
	}
	// 原样透传模式不替调用方降级：上游报错要原样回传
	got, ok = relayThinkEffort(off, learned, CompatPassthrough)
	if !ok || got != EffortNone {
		t.Fatalf("passthrough 模式应原样发 none，得到 %q ok=%v", got, ok)
	}
}

// TestEffortSetFromError 从上游错误体抽支持集合
func TestEffortSetFromError(t *testing.T) {
	cases := []struct {
		body string
		want []Effort
	}{
		{`{"error":{"message":"reasoning_effort must be one of [low, medium, high]"}}`,
			[]Effort{EffortLow, EffortMedium, EffortHigh}},
		{`{"error":{"message":"invalid effort: none, supported: low|medium|high|xhigh"}}`,
			[]Effort{EffortNone, EffortLow, EffortMedium, EffortHigh, EffortXHigh}},
		// 只提到一个档位不可信：多半是类型错误文案
		{`{"error":{"message":"reasoning_effort must be a string"}}`, nil},
		{``, nil},
	}
	for _, c := range cases {
		got := effortSetFromError(c.body)
		if len(got) != len(c.want) {
			t.Fatalf("错误体 %q → %v，期望 %v", c.body, got, c.want)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Fatalf("错误体 %q → %v，期望 %v", c.body, got, c.want)
			}
		}
	}
}

// TestRelayEffortFromRejection 关闭被拒 → 换算成集合里最低档
func TestRelayEffortFromRejection(t *testing.T) {
	body := map[string]any{"reasoning_effort": "none"}
	off := ThinkingIntent{Want: ThinkOff, Effort: EffortNone}
	got, ok := relayEffortFromRejection(body, `{"message":"one of low, medium, high"}`, off)
	if !ok || got != EffortLow {
		t.Fatalf("关闭被拒应换算成 low，得到 %q ok=%v", got, ok)
	}
	// 集合里本来就有关闭 → 说明拒绝与取值无关，不该重试
	_, ok = relayEffortFromRejection(body, `{"message":"one of none, low, high"}`, off)
	if ok {
		t.Fatalf("集合含 none 时不应重试")
	}
}

// TestNormalizeRelayEffortKeepsOff 关闭不参与「就近归一」
func TestNormalizeRelayEffortKeepsOff(t *testing.T) {
	a := &App{}
	src := map[string]any{"id": 0, "protocol": "workbuddy"}
	body := map[string]any{"reasoning_effort": "none"}
	got := a.NormalizeRelayEffort(body, src, "m")
	if got["reasoning_effort"] != "none" {
		t.Fatalf("关闭不得被归一成别的档位，得到 %v", got["reasoning_effort"])
	}
}
