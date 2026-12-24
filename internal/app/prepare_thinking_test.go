// ds_opt 注入思考时补最低档位；客户端已给档位不覆盖；workBuddy 剥离历史思考。
package app

import "testing"

func TestApplyThinkingModeDsOptAddsLowestEffort(t *testing.T) {
	a := &App{}
	body := map[string]any{}
	src := map[string]any{"thinking_protocol": "reasoning_effort"}
	a.applyThinkingMode(body, "deepseek-flash", src, map[string]any{"ds_opt": 1})
	if _, ok := body["thinking"]; !ok {
		t.Fatal("ds_opt 应注入 thinking 开关")
	}
	if got := body["reasoning_effort"]; got != string(EffortMinimal) {
		t.Fatalf("ds_opt 应补最低可用档 minimal，实际 %v", got)
	}
}

func TestApplyThinkingModeKeepsClientEffort(t *testing.T) {
	a := &App{}
	body := map[string]any{"reasoning_effort": "high"}
	src := map[string]any{"thinking_protocol": "reasoning_effort"}
	a.applyThinkingMode(body, "deepseek-flash", src, map[string]any{"ds_opt": 1})
	if got := body["reasoning_effort"]; got != "high" {
		t.Fatalf("客户端显式档位不应被覆盖，实际 %v", got)
	}
}

func TestApplyThinkingModeNoEffortWhenFormUnknown(t *testing.T) {
	a := &App{}
	body := map[string]any{}
	a.applyThinkingMode(body, "deepseek-flash", map[string]any{}, map[string]any{"ds_opt": 1})
	if _, ok := body["reasoning_effort"]; ok {
		t.Fatalf("能力形态未知时不应猜字段：%v", body)
	}
}

func TestWorkBuddyPrepareBodyStripsHistoryReasoning(t *testing.T) {
	body := map[string]any{"messages": []any{
		map[string]any{"role": "assistant", "content": "ok", "reasoning_content": "旧思考"},
		map[string]any{"role": "user", "content": "问题"},
	}}
	out := noSettingsApp().WorkBuddyPrepareBody(body, "")
	msgs := out["messages"].([]any)
	for _, m := range msgs {
		if _, ok := m.(map[string]any)["reasoning_content"]; ok {
			t.Fatalf("历史 reasoning_content 不应再发给上游：%v", m)
		}
	}
}

// workBuddy 自动注入的最低档必须收尾成开关：上游只认开关，不发档位。
func TestApplyThinkingModeWorkBuddyLowestEffortBecomesDisabled(t *testing.T) {
	a := &App{}
	body := map[string]any{}
	src := map[string]any{"id": 79, "protocol": "workbuddy", "thinking_protocol": "reasoning_effort"}
	a.applyThinkingMode(body, "deepseek-v4.1-flash", src, map[string]any{"ds_opt": 1})
	if got := body["reasoning_effort"]; got != nil {
		t.Fatalf("workbuddy 最低档不应发 reasoning_effort，实际 %v", got)
	}
	th, _ := body["thinking"].(map[string]any)
	if th == nil || th["type"] != "disabled" {
		t.Fatalf("workbuddy 最低档应发 thinking.type=disabled，实际 %v", body)
	}
}
