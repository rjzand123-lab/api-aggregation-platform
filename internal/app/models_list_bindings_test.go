// /v1/models 公共模型 + upstreams 装配测试（纯函数，无 DB）：同名不同能力保留。
package app

import (
	"reflect"
	"testing"
)

func TestModelsListSamePublicModelDifferentCapabilities(t *testing.T) {
	pub, pubID := "deepseek-flash", "free/deepseek-flash"
	srcA := map[string]any{"id": 1, "name": "渠道A", "provider_id": 5}
	srcB := map[string]any{"id": 2}
	idA := ModelIdentity{ClientAlias: pub, SourceID: 1, ProviderID: 5, SourceModelID: "up-a", UpstreamModel: "up-a", CapabilityModelID: "up-a"}
	idB := ModelIdentity{ClientAlias: pub, SourceID: 2, SourceModelID: "up-b", UpstreamModel: "up-b", CapabilityModelID: "up-b"}
	winA, winB := 128000, 64000
	capA := &ModelCapability{ContextWindow: &winA}
	capB := &ModelCapability{ContextWindow: &winB}
	uA := buildModelUpstream(srcA, idA, capA, true, "供应商A")
	uB := buildModelUpstream(srcB, idB, capB, true, "")

	refA := srcModelRef{srcID: 1, model: "up-a", pubName: pub, pubID: pubID, tier: 0, src: srcA, id: idA}
	refB := srcModelRef{srcID: 2, model: "up-b", pubName: pub, pubID: pubID, tier: 0, src: srcB, id: idB}
	byPubID := map[string][]srcModelRef{pubID: {refA, refB}}

	row := buildModelRow(refA, 100, byPubID, []ModelUpstream{uA, uB}, nil)
	if len(row.Upstreams) != 2 {
		t.Fatalf("同名两源应输出两条 upstream，实际 %d", len(row.Upstreams))
	}
	if row.Capability != nil {
		t.Fatalf("能力分歧时顶层不应输出 capabilities，实际 %v", row.Capability)
	}
	if row.Upstreams[0].Provider != "供应商A" || row.Upstreams[0].Channel != "渠道A" || row.Upstreams[0].ChannelID != 1 {
		t.Fatalf("第一条 upstream 展示字段不符：%+v", row.Upstreams[0])
	}
	if row.Upstreams[1].Channel != "2" || row.Upstreams[1].UpstreamModel != "up-b" {
		t.Fatalf("第二条 upstream 应以渠道 id 兜底：%+v", row.Upstreams[1])
	}
	if v := row.Upstreams[0].Capabilities["context_window"]; v != 128000 {
		t.Fatalf("第一条 upstream 能力被覆盖：%v", v)
	}
	if v := row.Upstreams[1].Capabilities["context_window"]; v != 64000 {
		t.Fatalf("第二条 upstream 能力被覆盖：%v", v)
	}

	// 同能力时顶层输出同一份兼容能力
	uBsame := buildModelUpstream(srcB, idB, capA, true, "")
	rowSame := buildModelRow(refA, 100, byPubID, []ModelUpstream{uA, uBsame}, nil)
	if rowSame.Capability == nil || rowSame.Capability["context_window"] != 128000 {
		t.Fatalf("同能力时顶层应输出 capabilities：%v", rowSame.Capability)
	}
	// 一份有能力、一份无能力也视为分歧
	uEmpty := buildModelUpstream(srcB, idB, nil, false, "")
	if len(uEmpty.Capabilities) != 0 {
		t.Fatalf("缺失能力不应输出 capabilities：%v", uEmpty.Capabilities)
	}
	rowMix := buildModelRow(refA, 100, byPubID, []ModelUpstream{uA, uEmpty}, nil)
	if rowMix.Capability != nil {
		t.Fatalf("能力缺失/存在混用时顶层不应输出：%v", rowMix.Capability)
	}
}

func TestModelTopCapabilitiesConsistency(t *testing.T) {
	if got := modelTopCapabilities(nil); got != nil {
		t.Fatal("无 upstream 时不应有顶层能力")
	}
	same1 := map[string]any{"reasoning_effort": []string{"low", "high"}, "context_window": 1000}
	same2 := map[string]any{"context_window": 1000, "reasoning_effort": []string{"low", "high"}}
	ups := []ModelUpstream{{Capabilities: same1}, {Capabilities: same2}}
	got := modelTopCapabilities(ups)
	if got == nil || !reflect.DeepEqual(got, same2) {
		t.Fatalf("同能力（键序不同）应视为一致：%v", got)
	}
	diff := []ModelUpstream{{Capabilities: same1}, {Capabilities: map[string]any{"context_window": 2000}}}
	if got := modelTopCapabilities(diff); got != nil {
		t.Fatalf("能力分歧应返回 nil：%v", got)
	}
}

func TestModelsSourcePublicNamesModes(t *testing.T) {
	src := map[string]any{
		"models":        `["real-a","real-b","*"]`,
		"model_aliases": `{"real-a":"alias-a"}`,
	}
	bindings := []ModelBinding{
		{PublicModel: "pub-bind", Status: 1},
		{PublicModel: "alias-a", Status: 1},
		{PublicModel: "off", Status: 0},
	}
	cases := []struct {
		mode string
		want []string
	}{
		{"legacy", []string{"alias-a", "real-b"}},
		{"new", []string{"pub-bind", "alias-a"}},
		{"both", []string{"alias-a", "real-b", "pub-bind"}},
	}
	for _, c := range cases {
		if got := modelsSourcePublicNames(c.mode, src, bindings); !reflect.DeepEqual(got, c.want) {
			t.Fatalf("mode=%s：得到 %v，期望 %v", c.mode, got, c.want)
		}
	}
}
