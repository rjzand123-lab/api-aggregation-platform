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

func TestTraeForcedLightOnlyForLowIntent(t *testing.T) {
	low, minimal, high := "low", "minimal", "high"
	for _, wanted := range []string{"low", "minimal", "min", " LOW "} {
		v, ok := traeForcedLight(&wanted, true)
		if !ok || v != "light" {
			t.Fatalf("%q 应强制为 light，实际 %q/%v", wanted, v, ok)
		}
	}
	if _, ok := traeForcedLight(&low, false); ok {
		t.Fatal("关闭开关后不得强制 light")
	}
	if _, ok := traeForcedLight(&high, true); ok {
		t.Fatal("high 不应被低思考开关改写")
	}
	if _, ok := traeForcedLight(&minimal, true); !ok {
		t.Fatal("minimal 应属于低思考")
	}

	// 默认 App（无 DB/无缓存）必须走开启的缺省值，并在查能力表前返回 light。
	a := &App{}
	if got := a.traeEffortResolve(nil, "DeepSeek-V4-Flash", "solo_agent", &low); got == nil || *got != "light" {
		t.Fatalf("解析器默认应把 low 发成 light，实际 %v", got)
	}
}
