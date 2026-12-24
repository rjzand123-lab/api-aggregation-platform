// 模型注册中心测试：纯函数覆盖能力 JSON/哈希/校验，DB 用例连不上库或缺表则跳过。
package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"aiapigo/internal/config"
	"aiapigo/internal/mydb"
)

// ---- 纯函数：能力类型与规范化 ----

func TestModelCapabilityUnknownSemantics(t *testing.T) {
	var zero ModelCapability
	if zero.hasAny() {
		t.Fatal("全未知能力不应视为已声明")
	}
	if got := zero.ToMap(); len(got) != 0 {
		t.Fatalf("全未知能力 ToMap 应为空，实际 %v", got)
	}
	if zero.CanonicalJSON() != "{}" {
		t.Fatalf("全未知能力规范 JSON 应为 {}，实际 %s", zero.CanonicalJSON())
	}

	// null / 缺失键保持未知（nil），false 是「明确不支持」而不是未知
	m := map[string]any{
		"context_window":   nil,
		"tools":            false,
		"vision":           true,
		"reasoning":        nil,
		"reasoning_effort": []any{"low", "high", "low"},
	}
	var c ModelCapability
	c.FromMap(m)
	if c.ContextWindow != nil {
		t.Fatalf("null 的 context_window 应保持未知，实际 %v", *c.ContextWindow)
	}
	if c.Tools == nil || *c.Tools {
		t.Fatalf("明确 false 的 tools 应保留为 false，实际 %v", c.Tools)
	}
	if c.Vision == nil || !*c.Vision {
		t.Fatalf("true 的 vision 未解析：%v", c.Vision)
	}
	if c.Reasoning != nil {
		t.Fatalf("null 的 reasoning 应保持未知")
	}
	if c.ReasoningEffort == nil || c.ReasoningEffort.Levels == nil {
		t.Fatalf("reasoning_effort 档位未解析：%+v", c.ReasoningEffort)
	}
	if len(c.ReasoningEffort.Levels) != 2 || c.ReasoningEffort.Levels[0] != "low" {
		t.Fatalf("reasoning_effort 去重或顺序错误：%v", c.ReasoningEffort.Levels)
	}
	out := c.ToMap()
	if _, ok := out["context_window"]; ok {
		t.Fatal("未知键不应出现在 ToMap")
	}
	if v, ok := out["tools"].(bool); !ok || v {
		t.Fatalf("tools 应输出 bool false：%v", out["tools"])
	}
}

func TestCapabilityCanonicalJSONAndHashStable(t *testing.T) {
	tools := false
	win := 128000
	c1 := ModelCapability{Tools: &tools, ContextWindow: &win}
	c2 := ModelCapability{ContextWindow: &win, Tools: &tools}
	if c1.CanonicalJSON() != c2.CanonicalJSON() {
		t.Fatalf("字段赋值顺序不应影响规范 JSON：%s vs %s", c1.CanonicalJSON(), c2.CanonicalJSON())
	}
	if c1.CapabilityHash() != c2.CapabilityHash() {
		t.Fatal("相同能力哈希应相等")
	}
	if len(c1.CapabilityHash()) != 40 {
		t.Fatalf("sha1 哈希长度应为 40，实际 %d", len(c1.CapabilityHash()))
	}
	other := 64000
	c3 := ModelCapability{ContextWindow: &other, Tools: &tools}
	if c1.CapabilityHash() == c3.CapabilityHash() {
		t.Fatal("能力变化时哈希应变化（用于快照去重键）")
	}
	if strings.Contains(c1.CanonicalJSON(), "vision") {
		t.Fatalf("未知键不应写入规范 JSON：%s", c1.CanonicalJSON())
	}
}

func TestMCParseCapabilityJSON(t *testing.T) {
	if _, ok := mcCapFromJSON(""); ok {
		t.Fatal("空串不应命中")
	}
	if _, ok := mcCapFromJSON("null"); ok {
		t.Fatal("null 不应命中")
	}
	if _, ok := mcCapFromJSON("{bad"); ok {
		t.Fatal("非法 JSON 不应命中")
	}
	if _, ok := mcCapFromJSON(`{"unknown_key":1}`); ok {
		t.Fatal("只有未知键不应命中")
	}
	c, ok := mcCapFromJSON(`{"streaming":true,"context_window":8192}`)
	if !ok || c.ContextWindow == nil || *c.ContextWindow != 8192 || c.Streaming == nil || !*c.Streaming {
		t.Fatalf("合法能力解析失败：ok=%v cap=%+v", ok, c)
	}
}

// ---- 纯函数：绑定校验与匹配 ----

func mcIntP(v int) *int { return &v }

func TestValidateBindingInput(t *testing.T) {
	cases := []struct {
		name string
		in   BindingInput
		want string
	}{
		{"空公共名", BindingInput{ChannelID: mcIntP(1), UpstreamModel: "u"}, "公共模型名不能为空"},
		{"含斜杠", BindingInput{PublicModel: "free/x", ChannelID: mcIntP(1), UpstreamModel: "u"}, "斜杠"},
		{"通配", BindingInput{PublicModel: "*", ChannelID: mcIntP(1), UpstreamModel: "u"}, "*"},
		{"渠道为空", BindingInput{PublicModel: "p", UpstreamModel: "u"}, "渠道"},
		{"渠道非正", BindingInput{PublicModel: "p", ChannelID: mcIntP(0), UpstreamModel: "u"}, "渠道"},
		{"上游为空", BindingInput{PublicModel: "p", ChannelID: mcIntP(1), UpstreamModel: "  "}, "上游模型名不能为空"},
		{"优先级负数", BindingInput{PublicModel: "p", ChannelID: mcIntP(1), UpstreamModel: "u", Priority: -1}, "优先级"},
		{"状态非法", BindingInput{PublicModel: "p", ChannelID: mcIntP(1), UpstreamModel: "u", Status: 2}, "状态"},
	}
	for _, c := range cases {
		_, msg := validateBindingInput(c.in)
		if msg == "" || !strings.Contains(msg, c.want) {
			t.Fatalf("%s：期望含「%s」的错误，实际 %q", c.name, c.want, msg)
		}
	}
	got, msg := validateBindingInput(BindingInput{
		PublicModel: "  deepseek-flash ", ChannelID: mcIntP(7), UpstreamModel: " deepseek-v4 ",
	})
	if msg != "" {
		t.Fatalf("合法输入被拒：%s", msg)
	}
	if got.PublicModel != "deepseek-flash" || got.UpstreamModel != "deepseek-v4" {
		t.Fatalf("未做去空格归一：%+v", got)
	}
	if got.Priority != 100 || got.MigratedFrom != "manual" {
		t.Fatalf("默认值未补齐：%+v", got)
	}
}

func TestConflictWithOtherPublic(t *testing.T) {
	in := BindingInput{PublicModel: "pub-a", ChannelID: mcIntP(5), UpstreamModel: "up-1"}
	// 同渠道同上游已绑到别的公共模型 → 冲突
	if other := conflictWithOtherPublic([]ModelBinding{
		{ID: 1, PublicModel: "pub-b", ChannelID: mcIntP(5), UpstreamModel: "UP-1"},
	}, in); other != "pub-b" {
		t.Fatalf("应报冲突 pub-b，实际 %q", other)
	}
	// 同公共模型（大小写不敏感）或自身 ID 不算冲突
	if other := conflictWithOtherPublic([]ModelBinding{
		{ID: 1, PublicModel: "PUB-A", ChannelID: mcIntP(5), UpstreamModel: "up-1"},
		{ID: 2, PublicModel: "pub-b", ChannelID: mcIntP(5), UpstreamModel: "up-1"},
	}, BindingInput{ID: 2, PublicModel: "pub-a", ChannelID: mcIntP(5), UpstreamModel: "up-1"}); other != "" {
		t.Fatalf("不应报冲突，实际 %q", other)
	}
	// 不同渠道不冲突
	if other := conflictWithOtherPublic([]ModelBinding{
		{ID: 1, PublicModel: "pub-b", ChannelID: mcIntP(6), UpstreamModel: "up-1"},
	}, in); other != "" {
		t.Fatalf("不同渠道不应冲突，实际 %q", other)
	}
}

func TestMCPickBinding(t *testing.T) {
	list := []ModelBinding{
		{ID: 1, PublicModel: "deepseek-flash", Priority: 10, Status: 1},
		{ID: 2, PublicModel: "deepseek-flash", Priority: 20, Status: 1},
		{ID: 3, PublicModel: "hidden", Priority: 1, Status: 0},
	}
	if b, ok := mcPickBinding(list, "DeepSeek-Flash"); !ok || b.ID != 1 {
		t.Fatalf("应取第一条启用绑定 id=1，实际 %+v ok=%v", b, ok)
	}
	if _, ok := mcPickBinding(list, "free/deepseek-flash"); ok {
		t.Fatal("含 / 的公共模型不应命中")
	}
	if _, ok := mcPickBinding(list, "hidden"); ok {
		t.Fatal("停用绑定不应命中")
	}
}

// ---- DB 用例（缺表/连不上库则跳过；写入行用后即删） ----

func mcSkipIfNoTable(t *testing.T, a *App, table string) {
	t.Helper()
	if !a.tableExists(table) {
		t.Skipf("表 %s 不存在（由 p3-migrate 创建），跳过", table)
	}
}

// mcTestApp 只连库、不执行任何 DDL（新表由 p3-migrate 迁移创建，缺表则跳过）。
func mcTestApp(t *testing.T) *App {
	t.Helper()
	cfg, err := config.Load("../..")
	if err != nil {
		t.Skipf("读不到配置，跳过：%v", err)
	}
	pool := mydb.Open(mydb.Config{
		Host: cfg.DB.Host, Port: cfg.DB.Port,
		User: cfg.DB.User, Pass: cfg.DB.Pass, DBName: cfg.DB.Name,
		Timeout: 5 * time.Second, PoolSize: 8,
	})
	if _, err := pool.Query("SELECT 1"); err != nil {
		t.Skipf("连不上 MySQL，跳过：%v", err)
	}
	return &App{DB: pool}
}

func TestBindingCRUDAndConflictDB(t *testing.T) {
	a := mcTestApp(t)
	mcSkipIfNoTable(t, a, tableModelAliasBindings)
	ch := 1900000000 + int(time.Now().UnixNano()%1000000)
	prefix := fmt.Sprintf("__mc_test_%d", time.Now().UnixNano())
	t.Cleanup(func() { a.DB.Exec("DELETE FROM "+tableModelAliasBindings+" WHERE channel_id = ?", ch) })

	pub1, pub2 := prefix+"_a", prefix+"_b"
	id1, msg := a.SaveBinding(BindingInput{PublicModel: pub1, ChannelID: &ch, UpstreamModel: "up-1"})
	if msg != "" || id1 <= 0 {
		t.Fatalf("新增绑定失败：id=%d msg=%s", id1, msg)
	}
	// 同一 (channel, upstream) 绑到另一个公共模型 → 拒绝
	if _, msg := a.SaveBinding(BindingInput{PublicModel: pub2, ChannelID: &ch, UpstreamModel: "up-1"}); !strings.Contains(msg, "已绑定") {
		t.Fatalf("重复上游绑他人应被拒，实际 %q", msg)
	}
	// 同一 (channel, public) 允许多上游模型
	id2, msg := a.SaveBinding(BindingInput{PublicModel: pub1, ChannelID: &ch, UpstreamModel: "up-2", Priority: 50})
	if msg != "" || id2 <= 0 {
		t.Fatalf("同公共模型多上游应允许：id=%d msg=%s", id2, msg)
	}
	// 完全相同的三元组 → 唯一键拒绝
	if _, msg := a.SaveBinding(BindingInput{PublicModel: pub1, ChannelID: &ch, UpstreamModel: "up-2"}); msg == "" {
		t.Fatal("重复绑定应被唯一键拒绝")
	}
	list := a.ListBindings(BindingFilter{ChannelID: ch})
	if len(list) != 2 {
		t.Fatalf("列表应有 2 条，实际 %d", len(list))
	}
	// 更新：改 priority
	if _, msg := a.SaveBinding(BindingInput{ID: id2, PublicModel: pub1, ChannelID: &ch, UpstreamModel: "up-2", Priority: 5}); msg != "" {
		t.Fatalf("更新绑定失败：%s", msg)
	}
	got := a.ListBindings(BindingFilter{ChannelID: ch, PublicModel: pub1})
	if len(got) != 2 || got[0].ID != id2 || got[0].Priority != 5 {
		t.Fatalf("更新后排序/优先级不符：%+v", got)
	}
	// 删除
	if msg := a.DeleteBinding(id1); msg != "" {
		t.Fatalf("删除失败：%s", msg)
	}
	if msg := a.DeleteBinding(id1); msg != "绑定不存在" {
		t.Fatalf("重复删除应报不存在，实际 %q", msg)
	}
	// 不存在的渠道不命中
	if b, ok := a.ResolveUpstreamModel(ch, pub1); ok || b != nil {
		t.Fatalf("渠道不存在时 ResolveUpstreamModel 应不命中：%+v", b)
	}
}

func TestSnapshotCapabilityDedupDB(t *testing.T) {
	a := mcTestApp(t)
	mcSkipIfNoTable(t, a, tableModelCapabilitySnapshots)
	ch := 1800000000 + int(time.Now().UnixNano()%1000000)
	up := fmt.Sprintf("__mc_test_%d", time.Now().UnixNano())
	t.Cleanup(func() { a.DB.Exec("DELETE FROM "+tableModelCapabilitySnapshots+" WHERE channel_id = ?", ch) })

	win := 128000
	cap1 := ModelCapability{ContextWindow: &win}
	id1, err := a.SnapshotCapability(ch, up, cap1, "")
	if err != nil || id1 <= 0 {
		t.Fatalf("首次写快照失败：id=%d err=%v", id1, err)
	}
	id2, err := a.SnapshotCapability(ch, up, cap1, "probe")
	if err != nil || id2 != id1 {
		t.Fatalf("同哈希应复用 id=%d，实际 id=%d err=%v", id1, id2, err)
	}
	other := 64000
	id3, err := a.SnapshotCapability(ch, up, ModelCapability{ContextWindow: &other}, "manual")
	if err != nil || id3 == id1 || id3 <= 0 {
		t.Fatalf("能力变化应新增快照：id=%d err=%v", id3, err)
	}
	// 最新快照优先
	eff, ok := a.EffectiveCapability(ch, up)
	if !ok || eff.ContextWindow == nil || *eff.ContextWindow != other {
		t.Fatalf("EffectiveCapability 应取最新快照：ok=%v cap=%+v", ok, eff)
	}
	// 未命中返回 nil,false 而非 0 伪装
	if c, ok := a.EffectiveCapability(ch, up+"_none"); ok || c != nil {
		t.Fatalf("未命中应返回 nil,false：%+v", c)
	}
}

func TestConfigSwitchesDefaults(t *testing.T) {
	a := mcTestApp(t)
	if got := a.ModelBindingsSource(); got != "both" {
		t.Fatalf("默认 model_bindings_source 应为 both，实际 %q", got)
	}
	if !a.ModelCenterSnapshotWrite() {
		t.Fatal("默认 model_center_snapshot_write 应为 true")
	}
	if _, err := (&App{}).RebuildAbilitiesFromBindings(); err == nil {
		t.Fatal("DB 不可用时重建应返回错误")
	}
}
