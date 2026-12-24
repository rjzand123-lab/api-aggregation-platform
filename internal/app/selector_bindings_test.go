// 选源绑定过滤测试（纯函数）：new/legacy/both 三态与通配 * 语义。
package app

import "testing"

func TestSelectorSupportsModelModes(t *testing.T) {
	src := map[string]any{
		"id":            10,
		"models":        `["real-a"]`,
		"model_aliases": `{"real-a":"alias-a"}`,
	}
	alwaysHit := func() bool { return true }
	neverHit := func() bool { return false }

	// new：未配置绑定的模型不进候选；绑定命中可进；legacy 列表不再兜底
	if selectorSupportsModel("new", src, "real-a", neverHit) {
		t.Fatal("new 模式下未绑定应不支持")
	}
	if !selectorSupportsModel("new", src, "pub-b", alwaysHit) {
		t.Fatal("new 模式下绑定命中应支持")
	}
	if selectorSupportsModel("new", src, "alias-a", neverHit) {
		t.Fatal("new 模式不应回退旧别名列")
	}

	// legacy：保持旧 SourceSupports 行为，绑定命中也不影响
	if !selectorSupportsModel("legacy", src, "real-a", neverHit) {
		t.Fatal("legacy 模式下 models 明确列出应支持")
	}
	if !selectorSupportsModel("legacy", src, "alias-a", neverHit) {
		t.Fatal("legacy 模式下别名应支持")
	}
	if selectorSupportsModel("legacy", src, "pub-b", alwaysHit) {
		t.Fatal("legacy 模式不应看绑定表")
	}

	// both：并集，命中任一即支持
	if !selectorSupportsModel("both", src, "real-a", neverHit) {
		t.Fatal("both 模式下旧列命中应支持")
	}
	if !selectorSupportsModel("both", src, "pub-b", alwaysHit) {
		t.Fatal("both 模式下绑定命中应支持")
	}
	if selectorSupportsModel("both", src, "none", neverHit) {
		t.Fatal("both 模式下两者都未命中应不支持")
	}
}

func TestSelectorSupportsModelWildcard(t *testing.T) {
	wild := map[string]any{"id": 11, "models": `["*"]`}
	listed := map[string]any{"id": 12, "models": `["m1"]`}
	for _, mode := range []string{"new", "both"} {
		if !selectorSupportsModel(mode, wild, "anything", nil) {
			t.Fatalf("%s 模式通配源应接受任意模型", mode)
		}
		if selectorSupportsModel(mode, listed, "anything", nil) {
			t.Fatalf("%s 模式非通配且无绑定应拒绝", mode)
		}
	}
	if !selectorSupportsModel("legacy", wild, "anything", nil) {
		t.Fatal("legacy 模式通配源应接受任意模型")
	}
	// 无 models 字段：legacy 旧口径视为开放，new 必须显式通配或绑定命中
	empty := map[string]any{"id": 13}
	if !selectorSupportsModel("legacy", empty, "x", nil) {
		t.Fatal("legacy 下 models 缺失应保持旧行为")
	}
	if selectorSupportsModel("new", empty, "x", nil) {
		t.Fatal("new 下 models 缺失且无绑定应拒绝")
	}
}
