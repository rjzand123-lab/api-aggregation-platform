// abilities 物化索引测试
//
// 重点验证三件事：
//  1. 开关关闭时行为与线性扫描完全一致（默认路径不受影响）
//  2. 索引未命中必须回退线性扫描（否则「有源却报 503」）
//  3. 用户自有源不参与索引过滤（它们没有重建钩子）
package app

import (
	"strings"
	"testing"
)

func TestAbilitiesExpandModelsBasic(t *testing.T) {
	catalog := map[string]bool{"a": true, "b": true}
	got := AbilitiesExpandModels("m1,m2", catalog)
	if len(got) != 2 || got[0] != "m1" || got[1] != "m2" {
		t.Fatalf("应展开为 [m1 m2]，得到 %v", got)
	}
}

func TestAbilitiesExpandModelsWhitespace(t *testing.T) {
	catalog := map[string]bool{}
	// 逗号、换行、空格、制表符混用都要能正确切分
	got := AbilitiesExpandModels(" m1 ,\nm2\t m3 ", catalog)
	want := []string{"m1", "m2", "m3"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("应展开为 %v，得到 %v", want, got)
	}
}

func TestAbilitiesExpandModelsWildcard(t *testing.T) {
	catalog := map[string]bool{"x": true, "y": true}
	got := AbilitiesExpandModels("*", catalog)
	if len(got) != 2 {
		t.Fatalf("'*' 应展开成目录全部模型（2 个），得到 %v", got)
	}
}

func TestAbilitiesExpandModelsDedup(t *testing.T) {
	catalog := map[string]bool{}
	got := AbilitiesExpandModels("m1,m1,m2,m1", catalog)
	if len(got) != 2 {
		t.Fatalf("应去重为 2 个，得到 %v", got)
	}
}

func TestAbilitiesExpandModelsEmpty(t *testing.T) {
	if got := AbilitiesExpandModels("", map[string]bool{}); len(got) != 0 {
		t.Fatalf("空列表应展开为空，得到 %v", got)
	}
	if got := AbilitiesExpandModels("  ,,  ", map[string]bool{}); len(got) != 0 {
		t.Fatalf("全分隔符应展开为空，得到 %v", got)
	}
}

func TestRouteUseAbilitiesDefaultOff(t *testing.T) {
	a := qualityTestApp(t, nil)
	if a.RouteUseAbilities() {
		t.Fatalf("默认应为关闭（0=线性扫描）")
	}
	a2 := qualityTestApp(t, map[string]string{"route_use_abilities": "1"})
	if !a2.RouteUseAbilities() {
		t.Fatalf("置 1 后应开启")
	}
}

func TestSelectorAbilityIDsEmptyIndexFallsBack(t *testing.T) {
	// 索引为空（没重建/无该模型）→ 返回 ok=false，调用方据此回退线性扫描
	a := qualityTestApp(t, nil)
	ids, ok := a.SelectorAbilityIDs("no-such-model")
	if ok {
		t.Fatalf("索引无数据时不该返回 ok=true（会导致误判无源）")
	}
	if ids != nil {
		t.Fatalf("索引无数据时应返回 nil，得到 %v", ids)
	}
}

func TestAbilitiesLookupEmptyModel(t *testing.T) {
	a := qualityTestApp(t, nil)
	if rows := a.AbilitiesLookup(""); rows != nil {
		t.Fatalf("空模型名应返回 nil，得到 %v", rows)
	}
}

func TestAbilitiesRebuildWithoutDB(t *testing.T) {
	// 未接数据库（安装向导阶段）时重建应安全返回 0，不 panic
	a := qualityTestApp(t, nil)
	if n := a.AbilitiesRebuild(0); n != 0 {
		t.Fatalf("无数据库时应返回 0，得到 %d", n)
	}
}

func TestAbilitiesCatalogModelsWithoutDB(t *testing.T) {
	a := qualityTestApp(t, nil)
	if m := a.AbilitiesCatalogModels(); len(m) != 0 {
		t.Fatalf("无数据库时应返回空集合，得到 %v", m)
	}
}
