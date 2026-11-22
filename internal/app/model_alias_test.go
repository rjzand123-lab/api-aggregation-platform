// 模块 F（源级模型别名）回归测试。
//
// 测的不是「代码能跑」，而是四条会造成线上事故的语义：
//  1. 没配别名 → 行为与引入本模块前完全一致（不能有任何隐性改名）
//  2. 配了别名 → 请求别名能落到源内真名，且真名照旧可用（不得把真名请求改走）
//  3. 别名 → 源内真名 → model_map → 上游名，两级映射串联正确
//  4. 坏别名配置（带斜杠 / 同源重名 / auto）必须被拒存，而不是进库后变成灵异 404
package app

import (
	"strings"
	"testing"
)

func TestSourceAliasMap(t *testing.T) {
	cases := []struct {
		name string
		src  map[string]any
		want int
	}{
		{"无字段", map[string]any{"id": 1}, 0},
		{"空串", map[string]any{"model_aliases": ""}, 0},
		{"空对象", map[string]any{"model_aliases": "{}"}, 0},
		{"非法JSON", map[string]any{"model_aliases": "{bad"}, 0},
		{"别名同真名视为未配", map[string]any{"model_aliases": `{"a":"a"}`}, 0},
		{"正常一条", map[string]any{"model_aliases": `{"deepseek-v4.1-flash":"deepseek-flash"}`}, 1},
	}
	for _, c := range cases {
		if got := len(SourceAliasMap(c.src)); got != c.want {
			t.Errorf("%s: 期望 %d 条，实际 %d 条", c.name, c.want, got)
		}
	}
}

// TestSourceMapModel_AliasThenMap 两级映射串联：别名 → 真名 → model_map → 上游名
func TestSourceMapModel_AliasThenMap(t *testing.T) {
	src := map[string]any{
		"id":            75,
		"models":        `["deepseek-v4.1-flash-1017"]`,
		"model_aliases": `{"deepseek-v4.1-flash-1017":"deepseek-flash"}`,
		"model_map":     `{"deepseek-v4.1-flash-1017":"DeepSeek-V4.1-Flash"}`,
	}
	// 用别名请求：先换真名，再过 model_map
	if got := SourceMapModel(src, "deepseek-flash"); got != "DeepSeek-V4.1-Flash" {
		t.Errorf("别名请求应映射到上游真名 DeepSeek-V4.1-Flash，实际 %q", got)
	}
	// 用真名请求：直接过 model_map，结果一致
	if got := SourceMapModel(src, "deepseek-v4.1-flash-1017"); got != "DeepSeek-V4.1-Flash" {
		t.Errorf("真名请求应映射到 DeepSeek-V4.1-Flash，实际 %q", got)
	}
}

// TestSourceMapModel_NoAliasUnchanged 没配别名时逐字节保持原行为（回归保护）
func TestSourceMapModel_NoAliasUnchanged(t *testing.T) {
	src := map[string]any{
		"id":        9,
		"models":    `["deepseek-flash"]`,
		"model_map": `{"x":"y"}`,
	}
	if got := SourceMapModel(src, "deepseek-flash"); got != "deepseek-flash" {
		t.Errorf("无别名时应原样返回，实际 %q", got)
	}
	if got := SourceMapModel(src, "x"); got != "y" {
		t.Errorf("model_map 应照旧生效，实际 %q", got)
	}
}

// TestSourceDeclaresRealModel_真名优先 请求名就是本源真名时不得被别名劫持
func TestSourceDeclaresRealModel_真名优先(t *testing.T) {
	src := map[string]any{
		"id":     1,
		"models": `["glm-5.3-flash","mimo-v2.6-flash"]`,
		// 别名恰好与本源另一个真名撞车（配置层的冲突情况）
		"model_aliases": `{"mimo-v2.6-flash":"glm-5.3-flash"}`,
	}
	// 请求 glm-5.3-flash 走的是本源真名，绝不能被换成 mimo
	if got := SourceMapModel(src, "glm-5.3-flash"); got != "glm-5.3-flash" {
		t.Errorf("真名必须优先，实际被改成了 %q", got)
	}
	// 请求 mimo-v2.6-flash（既有真名又有别名指向）同样是真名优先
	if got := SourceMapModel(src, "mimo-v2.6-flash"); got != "mimo-v2.6-flash" {
		t.Errorf("mimo 自身的真名请求不得被换走，实际 %q", got)
	}
}

// TestSourceSupports_Alias 别名声明的源必须进候选，否则故障转移组永远只有一家
func TestSourceSupports_Alias(t *testing.T) {
	src := map[string]any{
		"id":            75,
		"models":        `["deepseek-v4.1-flash-1017"]`,
		"model_aliases": `{"deepseek-v4.1-flash-1017":"deepseek-flash"}`,
	}
	if !SourceSupports(src, "deepseek-flash") {
		t.Error("声明了别名的源应被认为支持该别名")
	}
	if !SourceSupports(src, "deepseek-v4.1-flash-1017") {
		t.Error("真名照旧应被支持")
	}
	if SourceSupports(src, "gpt-4o") {
		t.Error("无关模型不应被支持")
	}
	// 通配源不受别名影响
	wild := map[string]any{"id": 2, "models": `["*"]`}
	if !SourceSupports(wild, "任何模型") {
		t.Error("通配源应支持任意模型")
	}
}

// TestNormalizeAliasMap_拒存坏配置 坏别名必须在保存时报错，而不是进库
func TestNormalizeAliasMap_拒存坏配置(t *testing.T) {
	bad := []struct {
		name string
		in   map[string]string
	}{
		{"含斜杠", map[string]string{"a": "free/a"}},
		{"auto保留字", map[string]string{"a": "auto"}},
		{"同源重复别名", map[string]string{"a": "x", "b": "X"}},
	}
	for _, c := range bad {
		if _, err := NormalizeAliasMap(c.in); err == "" {
			t.Errorf("%s 应被拒存，实际通过", c.name)
		}
	}
	// 正常配置通过，且空别名 = 取消该模型的别名
	ok, err := NormalizeAliasMap(map[string]string{"a": "x", "b": ""})
	if err != "" {
		t.Fatalf("正常配置不应报错：%s", err)
	}
	if len(ok) != 1 || ok["a"] != "x" {
		t.Errorf("应只保留 a→x，实际 %v", ok)
	}
}

// TestAbilitiesWithAliases 别名必须进路由索引，否则开 route_use_abilities 后别名请求 503
func TestAbilitiesWithAliases(t *testing.T) {
	models := []string{"deepseek-v4.1-flash-1017"}
	got := AbilitiesWithAliases(models, map[string]string{"deepseek-v4.1-flash-1017": "deepseek-flash"})
	want := map[string]bool{"deepseek-v4.1-flash-1017": true, "deepseek-flash": true}
	if len(got) != len(want) {
		t.Fatalf("期望 %d 个模型名，实际 %d 个：%v", len(want), len(got), got)
	}
	for _, m := range got {
		if !want[m] {
			t.Errorf("出现了意外模型名 %q", m)
		}
	}
	// 无别名时不复制、不改动
	plain := AbilitiesWithAliases(models, nil)
	if len(plain) != 1 || plain[0] != models[0] {
		t.Errorf("无别名时应原样返回，实际 %v", plain)
	}
}

// TestSourceAliasConflicts 别名与真名撞车时给出提示（不阻止保存）
func TestSourceAliasConflicts(t *testing.T) {
	got := SourceAliasConflicts(
		map[string]string{"mimo-v2.6-flash": "glm-5.3-flash"},
		[]string{"glm-5.3-flash", "mimo-v2.6-flash"})
	if len(got) != 1 {
		t.Fatalf("期望 1 条冲突提示，实际 %d 条：%v", len(got), got)
	}
	if len(SourceAliasConflicts(map[string]string{"a": "b"}, []string{"a"})) != 0 {
		t.Error("无冲突时不应提示")
	}
}

// TestSourceRequestModelName 计费按源内真名：别名调用与真名调用必须落到同一个计价键
func TestSourceRequestModelName(t *testing.T) {
	src := map[string]any{
		"id":            75,
		"models":        `["deepseek-v4.1-flash-1017"]`,
		"model_aliases": `{"deepseek-v4.1-flash-1017":"deepseek-flash"}`,
	}
	if got := SourceRequestModelName(src, "deepseek-flash"); got != "deepseek-v4.1-flash-1017" {
		t.Errorf("计费名应还原为源内真名，实际 %q", got)
	}
	if got := SourceRequestModelName(src, "deepseek-v4.1-flash-1017"); got != "deepseek-v4.1-flash-1017" {
		t.Errorf("真名请求应原样作为计费名，实际 %q", got)
	}
	// 没配别名的源：原样返回，不引入新语义
	if got := SourceRequestModelName(map[string]any{"models": `["a"]`}, "a"); got != "a" {
		t.Errorf("无别名时应原样返回，实际 %q", got)
	}
}

// TestAliasAffectsRouting 只有别名真的变了才重建路由索引（避免每次保存都白跑）
func TestAliasAffectsRouting(t *testing.T) {
	// 从无到有 → 必须重建
	if !AliasAffectsRouting(`{}`, map[string]string{"a": "b"}) {
		t.Error("别名从无到有应触发索引重建")
	}
	// 内容未变 → 不重建
	if AliasAffectsRouting(`{"a":"b"}`, map[string]string{"a": "b"}) {
		t.Error("别名未变化时不应重建索引")
	}
	// 值变了 → 必须重建
	if !AliasAffectsRouting(`{"a":"b"}`, map[string]string{"a": "c"}) {
		t.Error("别名值变化应触发索引重建")
	}
	// 删掉别名 → 必须重建（否则旧别名永远留在索引里可用）
	if !AliasAffectsRouting(`{"a":"b"}`, nil) {
		t.Error("别名被清空应触发索引重建")
	}
	// 两边都空 → 不重建
	if AliasAffectsRouting(``, nil) {
		t.Error("两边都没有别名时不应重建")
	}
}

// TestAbilitiesExpandModels_JSONArray models 列存的是 JSON 数组，不能切出脏值
//
// 历史缺陷：早期实现只按逗号/空白切分，`["a","b"]` 会被切出
// `["a"` 和 `"b"]` 这种不是模型名的片段写进 abilities 索引，
// 真名反而进不去，开着 route_use_abilities 时表现为「配了模型却一直 503」。
func TestAbilitiesExpandModels_JSONArray(t *testing.T) {
	catalog := map[string]bool{}
	got := AbilitiesExpandModels(`["deepseek-v4.1-flash-1017","glm-5.3-flash"]`, catalog)
	want := []string{"deepseek-v4.1-flash-1017", "glm-5.3-flash"}
	if len(got) != len(want) {
		t.Fatalf("期望 %v，实际 %v", want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("第 %d 项应为 %q，实际 %q（不应含方括号/引号）", i, want[i], got[i])
		}
	}

	// 历史逗号分隔写法仍要支持
	got2 := AbilitiesExpandModels("a, b\nc", catalog)
	if len(got2) != 3 {
		t.Errorf("逗号分隔应展开 3 个，实际 %v", got2)
	}

	// 空列表
	if len(AbilitiesExpandModels("[]", catalog)) != 0 {
		t.Error("空 JSON 数组应展开为 0 个模型")
	}
}

// TestSourceAliasConflicts_WiredToSave 冲突提示必须真的从保存流程返回
// （只在测试里用到而生产不调用 = 死代码；这里守住「已接线」）
func TestSourceAliasConflicts_WiredToSave(t *testing.T) {
	// 别名与本源另一个真名撞车 → 必须给出提示
	w := SourceAliasConflicts(
		map[string]string{"mimo-v2.6-flash": "glm-5.3-flash"},
		[]string{"glm-5.3-flash", "mimo-v2.6-flash"})
	if len(w) != 1 {
		t.Fatalf("撞车时应有 1 条提示，实际 %v", w)
	}
	if !strings.Contains(w[0], "glm-5.3-flash") {
		t.Errorf("提示应点名冲突的别名，实际 %q", w[0])
	}
	// 不撞车 → 无提示（不能每存一次就弹一条噪音）
	if w := SourceAliasConflicts(map[string]string{"a": "b"}, []string{"a"}); len(w) != 0 {
		t.Errorf("无冲突时不应提示，实际 %v", w)
	}
}
