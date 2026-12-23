package app

import "testing"

func TestTraeHeaderTimeoutScope(t *testing.T) {
	if !useTraeHeaderTimeout(map[string]any{"protocol": "trae"}, true) {
		t.Fatal("Trae 流式应启用 30s 响应头等待")
	}
	if useTraeHeaderTimeout(map[string]any{"protocol": "trae"}, false) {
		t.Fatal("Trae 非流式不应使用响应头短超时")
	}
	if useTraeHeaderTimeout(map[string]any{"protocol": "openai"}, true) {
		t.Fatal("其他渠道不应被 Trae 的 30s 限制影响")
	}
}

// 低思考开关只认「客户端确实要低思考」，high 之类不得被它改写。
func TestTraeLightPreferenceOnlyForLowIntent(t *testing.T) {
	for _, wanted := range []string{"low", "minimal", "min", " LOW "} {
		if !traeLightPreference(wanted, true) {
			t.Fatalf("%q 应属于低思考意图", wanted)
		}
	}
	for _, wanted := range []string{"high", "extra_high", "medium"} {
		if traeLightPreference(wanted, true) {
			t.Fatalf("%q 不应被低思考开关改写", wanted)
		}
	}
	if traeLightPreference("low", false) {
		t.Fatal("关闭开关后不得再判定为低思考意图")
	}
}

// 强制 light 必须落在模型声明的可用档位里，否则放行给正常映射。
func TestTraeForcedLightRespectsDeclaredOptions(t *testing.T) {
	low := "low"
	if v, ok := traeForcedLight(&low, []string{"light", "high"}, true); !ok || v != "light" {
		t.Fatalf("声明含 light 时应强制 light，实际 %q/%v", v, ok)
	}
	if _, ok := traeForcedLight(&low, []string{"high", "extra_high"}, true); ok {
		t.Fatal("声明不含 light 时不得强制 light（会被上游静默忽略）")
	}
	// 无声明：无从判断上游能力，保持旧行为发 light（兼容性要求）。
	if v, ok := traeForcedLight(&low, nil, true); !ok || v != "light" {
		t.Fatalf("无声明时应保持旧行为发 light，实际 %q/%v", v, ok)
	}
	if _, ok := traeForcedLight(&low, nil, false); ok {
		t.Fatal("关闭开关后无声明也不得强制 light")
	}
}

// 钉住生产事故：deepseek-v4-flash 只声明 high/extra_high，客户端选 low
// 必须落到 high，而不是发上游不认的 light。
func TestTraeEffortPickDeclaredOnlyHigh(t *testing.T) {
	declared := `{"options":["high","extra_high"],"by_function":{"solo_agent":` +
		`{"support_thinking":true,"options":["high","extra_high"],"default_level":"high"}}}`
	available, def := traeEffortDeclared(declared, "solo_agent")

	cases := []struct {
		name      string
		requested *string
		want      string
	}{
		{"low 落到声明最低档 high", traeStrPtr("low"), "high"},
		{"minimal 同样落到 high", traeStrPtr("minimal"), "high"},
		{"extra_high 原样保留", traeStrPtr("extra_high"), "extra_high"},
		{"不传档位用声明 default_level", nil, "high"},
	}
	for _, c := range cases {
		got := traeEffortPick(available, def, c.requested, true)
		if got == nil || *got != c.want {
			t.Fatalf("%s：期望 %q，实际 %v", c.name, c.want, got)
		}
	}
}

// 声明里确实有 light 时仍要发 light，偏好开关不是失效了。
func TestTraeEffortPickDeclaredWithLight(t *testing.T) {
	available, def := traeEffortDeclared(`{"options":["light","high"],"default":"high"}`, "")
	got := traeEffortPick(available, def, traeStrPtr("low"), true)
	if got == nil || *got != "light" {
		t.Fatalf("声明含 light 时 low 应发 light，实际 %v", got)
	}
}

// 无声明：回退静态映射，low → light，与改造前完全一致。
func TestTraeEffortPickNoDeclaration(t *testing.T) {
	available, def := traeEffortDeclared("", "solo_agent")
	if len(available) != 0 {
		t.Fatalf("空声明不应产出可用档位，实际 %v", available)
	}
	got := traeEffortPick(available, def, traeStrPtr("low"), true)
	if got == nil || *got != "light" {
		t.Fatalf("无声明时 low 应回退静态映射为 light，实际 %v", got)
	}
	// 无声明且客户端没指定：不发档位（等同改造前）。
	if got := traeEffortPick(available, def, nil, true); got != nil {
		t.Fatalf("无声明且未指定时不应设置档位，实际 %v", *got)
	}
}

// 空 App（无 DB / 无缓存）不得因读声明而崩：src 为空时 traeModelEffortJSON
// 直接返回 ""，解析器应走「无声明」分支，即开关默认开启时 low 发 light。
func TestTraeEffortResolveWithoutDB(t *testing.T) {
	a := &App{}
	low := "low"
	if got := a.traeEffortResolve(nil, "DeepSeek-V4-Flash", "solo_agent", &low); got == nil || *got != "light" {
		t.Fatalf("无声明时 low 应发 light，实际 %v", got)
	}
}

func traeStrPtr(s string) *string { return &s }
