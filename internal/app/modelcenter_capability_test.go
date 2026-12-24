// 能力查询测试：EffectiveCapability 优先级与 nil 未知语义、模型能力列映射。
package app

import (
	"fmt"
	"testing"
	"time"
)

func TestCapabilityColumnIntNilSemantics(t *testing.T) {
	if v, covered := capabilityColumnInt(nil, "context_window"); v != nil || covered {
		t.Fatal("nil 能力不应覆盖任何列")
	}
	win := 128000
	f := false
	tr := true
	c := &ModelCapability{ContextWindow: &win, Tools: &f, Vision: &tr}
	if v, ok := capabilityColumnInt(c, "context_window"); !ok || v == nil || *v != 128000 {
		t.Fatalf("context_window 映射错误：v=%v ok=%v", v, ok)
	}
	if v, ok := capabilityColumnInt(c, "supports_tools"); !ok || v == nil || *v != 0 {
		t.Fatalf("明确 false 应映射为 0：v=%v ok=%v", v, ok)
	}
	if v, ok := capabilityColumnInt(c, "supports_reasoning"); !ok || v != nil {
		t.Fatalf("未知 reasoning 应保持 nil：v=%v ok=%v", v, ok)
	}
	if v, ok := capabilityColumnInt(c, "vision"); !ok || v == nil || *v != 1 {
		t.Fatalf("vision=true 应映射为 1：v=%v ok=%v", v, ok)
	}
	if v, ok := capabilityColumnInt(c, "context_mode"); v != nil || ok {
		t.Fatalf("context_mode 不在能力结构内，应由旧读取回退：v=%v ok=%v", v, ok)
	}
}

func TestModelCapIntForUnknownWithoutDB(t *testing.T) {
	a := &App{}
	src := map[string]any{"id": 7, "models": `["m"]`}
	if got := a.ModelCapIntFor(src, "m", "context_window"); got != nil {
		t.Fatalf("无 DB 时应为未知 nil，实际 %v", *got)
	}
	if c, ok := a.EffectiveCapability(7, "m"); ok || c != nil {
		t.Fatalf("无 DB 时 EffectiveCapability 应为 nil,false：%+v ok=%v", c, ok)
	}
	var nilApp *App
	if got := nilApp.ModelCapIntFor(src, "m", "context_window"); got != nil {
		t.Fatalf("nil App 应返回 nil")
	}
}

func TestEffectiveCapabilityPriorityDB(t *testing.T) {
	a := newProductTestApp(t)
	for _, tb := range []string{tableModelCapabilitySnapshots, tableModelDefinitions, tableModelMeta} {
		if !a.tableExists(tb) {
			t.Skipf("表 %s 不存在（由 p3-migrate 创建），跳过", tb)
		}
	}
	ch := 1700000000 + int(time.Now().UnixNano()%1000000)
	up := fmt.Sprintf("__mc_cap_%d", time.Now().UnixNano())
	t.Cleanup(func() {
		a.DB.Exec("DELETE FROM "+tableModelCapabilitySnapshots+" WHERE channel_id = ?", ch)
		a.DB.Exec("DELETE FROM "+tableModelDefinitions+" WHERE scope = 'upstream' AND model_key = ?", up)
		a.DB.Exec("DELETE FROM "+tableModelMeta+" WHERE source_id = ? AND model_id = ?", ch, up)
	})

	if _, _, err := a.DB.Exec(
		"INSERT INTO "+tableModelMeta+
			" (source_id, model_id, context_window, max_output_tokens, supports_tools, supports_reasoning, vision)"+
			" VALUES (?, ?, 11000, 1000, 1, NULL, 0)", ch, up); err != nil {
		t.Fatalf("写 model_meta 失败：%v", err)
	}
	cap1, ok := a.EffectiveCapability(ch, up)
	if !ok || cap1.ContextWindow == nil || *cap1.ContextWindow != 11000 {
		t.Fatalf("仅 model_meta 时应命中探测值：ok=%v cap=%+v", ok, cap1)
	}
	if cap1.Reasoning != nil {
		t.Fatal("model_meta 的 NULL reasoning 应保持未知")
	}

	if _, _, err := a.DB.Exec(
		"INSERT INTO "+tableModelDefinitions+" (model_key, scope, capabilities) VALUES (?, 'upstream', ?)"+
			" ON DUPLICATE KEY UPDATE capabilities = VALUES(capabilities)",
		up, `{"context_window":22000,"tools":false}`); err != nil {
		t.Fatalf("写 model_definitions 失败：%v", err)
	}
	cap2, ok := a.EffectiveCapability(ch, up)
	if !ok || cap2.ContextWindow == nil || *cap2.ContextWindow != 22000 {
		t.Fatalf("能力定义应优先于 model_meta：ok=%v cap=%+v", ok, cap2)
	}
	if cap2.Tools == nil || *cap2.Tools {
		t.Fatalf("定义里的明確 false tools 应保留：%+v", cap2.Tools)
	}

	snapID, err := a.SnapshotCapability(ch, up, ModelCapability{ContextWindow: intPP(33000)}, "probe")
	if err != nil || snapID <= 0 {
		t.Fatalf("写快照失败：id=%d err=%v", snapID, err)
	}
	cap3, ok := a.EffectiveCapability(ch, up)
	if !ok || cap3.ContextWindow == nil || *cap3.ContextWindow != 33000 {
		t.Fatalf("能力快照应优先于定义：ok=%v cap=%+v", ok, cap3)
	}
	if cap3.Tools != nil {
		t.Fatal("快照未声明 tools 时应为未知 nil（不被定义补值）")
	}
}

func intPP(v int) *int { return &v }
