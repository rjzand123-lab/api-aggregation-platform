// 模型身份解析测试（纯函数，无 DB）：新字段、能力覆盖、真名优先、与旧 SourceMapModel 对账。
package app

import "testing"

func TestResolveModelIdentityFieldsAndCapabilityOverride(t *testing.T) {
	src := map[string]any{
		"id":                   66,
		"provider_id":          7,
		"upstream_version":     "v4.1",
		"models":               `["DeepSeek-V4-Flash"]`,
		"model_aliases":        `{"DeepSeek-V4-Flash":"deepseek-flash"}`,
		"model_map":            `{"DeepSeek-V4-Flash":"DS-V4-Flash"}`,
		"model_map_capability": `{"deepseek-v4-flash":"cap-model"}`,
	}
	id := ResolveModelIdentity(src, "deepseek-flash")
	if id.ClientAlias != "deepseek-flash" || id.SourceID != 66 || id.ProviderID != 7 {
		t.Fatalf("基础字段不符：%+v", id)
	}
	if id.SourceModelID != "DeepSeek-V4-Flash" {
		t.Fatalf("别名应解析为源内真名，实际 %q", id.SourceModelID)
	}
	if id.UpstreamModel != "DS-V4-Flash" {
		t.Fatalf("model_map 应作用于 SourceModelID，实际 %q", id.UpstreamModel)
	}
	if id.CapabilityModelID != "cap-model" {
		t.Fatalf("model_map_capability 应大小写不敏感命中，实际 %q", id.CapabilityModelID)
	}
	if id.BindingID != 0 {
		t.Fatalf("纯函数入口不应有绑定 id，实际 %d", id.BindingID)
	}
	if id.UpstreamVersion != "v4.1" {
		t.Fatalf("上游版本应取自源字段，实际 %q", id.UpstreamVersion)
	}

	// 真名优先：请求本源真实模型名不做别名转换
	real := ResolveModelIdentity(src, "DeepSeek-V4-Flash")
	if real.SourceModelID != "DeepSeek-V4-Flash" || real.UpstreamModel != "DS-V4-Flash" {
		t.Fatalf("真名优先失败：%+v", real)
	}

	// 未配置 model_map_capability 时能力归属默认 SourceModelID
	src2 := map[string]any{
		"id":            66,
		"models":        `["DeepSeek-V4-Flash"]`,
		"model_aliases": `{"DeepSeek-V4-Flash":"deepseek-flash"}`,
		"model_map":     `{"DeepSeek-V4-Flash":"DS-V4-Flash"}`,
	}
	id2 := ResolveModelIdentity(src2, "deepseek-flash")
	if id2.CapabilityModelID != "DeepSeek-V4-Flash" {
		t.Fatalf("能力归属默认应等于 SourceModelID，实际 %q", id2.CapabilityModelID)
	}
}

func TestResolveModelIdentityLegacyReconcilesSourceMapModel(t *testing.T) {
	src := map[string]any{
		"id":            9,
		"models":        `["DeepSeek-V4-Flash","plain-model"]`,
		"model_aliases": `{"DeepSeek-V4-Flash":"deepseek-flash"}`,
		"model_map":     `{"DeepSeek-V4-Flash":"DS-UP","plain-model":"plain-up"}`,
	}
	for _, in := range []string{"deepseek-flash", "DeepSeek-V4-Flash", "plain-model", "unmapped"} {
		got := ResolveModelIdentity(src, in).UpstreamModelNameOf()
		want := SourceMapModel(src, in)
		if got != want {
			t.Fatalf("输入 %q：解析器 %q 与旧 SourceMapModel %q 不一致", in, got, want)
		}
	}

	// 大小写不敏感兜底：model_map 键与源内真名大小写不同
	src2 := map[string]any{
		"id":        9,
		"models":    `["DeepSeek-V4-Flash"]`,
		"model_map": `{"deepseek-v4-flash":"DS-UP"}`,
	}
	id := ResolveModelIdentity(src2, "DeepSeek-V4-Flash")
	if id.UpstreamModel != "DS-UP" {
		t.Fatalf("model_map 应大小写不敏感兜底，实际 %q", id.UpstreamModel)
	}
}

func TestResolveModelIdentityBindingModes(t *testing.T) {
	ch, pid := 10, 8
	src := map[string]any{
		"id":            10,
		"provider_id":   3,
		"models":        `["up-real","other"]`,
		"model_aliases": `{"up-real":"pub-legacy"}`,
		"model_map":     `{"up-real":"mapped-up"}`,
	}
	base := func(alias string) ModelIdentity {
		return ModelIdentity{ClientAlias: alias, SourceID: 10, ProviderID: 3}
	}
	binding := &ModelBinding{
		ID: 55, PublicModel: "pub-binding", ChannelID: &ch,
		UpstreamModel: "up-real", ProviderID: &pid, Status: 1,
	}

	// 绑定命中：SourceModelID/ProviderID/BindingID 来自绑定，随后应用 model_map
	id := resolveModelIdentity(src, "pub-binding", binding, "new", base("pub-binding"))
	if id.SourceModelID != "up-real" || id.UpstreamModel != "mapped-up" ||
		id.BindingID != 55 || id.ProviderID != 8 {
		t.Fatalf("绑定命中字段不符：%+v", id)
	}

	// new 未命中：只用绑定，不回落旧别名列
	missNew := resolveModelIdentity(src, "pub-legacy", nil, "new", base("pub-legacy"))
	if missNew.SourceModelID != "pub-legacy" || missNew.BindingID != 0 {
		t.Fatalf("new 未命中不应走旧别名：%+v", missNew)
	}

	// both 未命中：回退旧别名列（兼容期）
	missBoth := resolveModelIdentity(src, "pub-legacy", nil, "both", base("pub-legacy"))
	if missBoth.SourceModelID != "up-real" || missBoth.UpstreamModel != "mapped-up" || missBoth.BindingID != 0 {
		t.Fatalf("both 未命中应回退旧别名：%+v", missBoth)
	}

	// 真名优先：请求本源真实模型名时，冲突绑定不能把它改写成别的模型
	conflict := &ModelBinding{ID: 66, PublicModel: "other", ChannelID: &ch, UpstreamModel: "up-real", Status: 1}
	real := resolveModelIdentity(src, "other", conflict, "both", base("other"))
	if real.SourceModelID != "other" || real.BindingID != 0 {
		t.Fatalf("真名优先应忽略冲突绑定：%+v", real)
	}
}
