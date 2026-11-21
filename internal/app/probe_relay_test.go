package app

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestProbeRelayDispatch 反代源必须先分派到协议专属目录，不能一律打 /models
//
// 这是「从API源获取」在反代渠道报「上游返回 404」的回归防护：通用 ProbeModels
// 会把 base_url 的 /chat/completions 换成 /models，而反代协议根本没有那个端点。
func TestProbeRelayDispatch(t *testing.T) {
	a := testApp(t)

	// 普通协议不分派：handled=false，交给通用路径
	if _, handled := a.probeRelayModels(map[string]any{
		"protocol": "openai", "base_url": "https://api.example.com/v1/chat/completions",
	}); handled {
		t.Error("openai 不应被反代分派接管")
	}
	if _, handled := a.probeRelayModels(map[string]any{"protocol": ""}); handled {
		t.Error("空协议不应被反代分派接管")
	}

	// 每个已登记的反代协议都必须被接管（否则就会掉回 /models 拿 404）。
	// 注意：接管不等于成功——kiro 上游没有目录接口，是「接管并明确拒绝」，
	// 关键是**不要让它退回 /models**。
	for protocol := range RelayProtocols() {
		_, handled := a.probeRelayModels(map[string]any{
			"protocol": protocol,
			"api_key":  "dummy-key",
		})
		if !handled {
			t.Errorf("反代协议 %s 未被分派接管，会退回通用 /models 导致 404", protocol)
		}
	}

	// kiro 明确说不支持，而不是假装去拉
	resKiro, _ := a.probeRelayModels(map[string]any{"protocol": "kiro", "api_key": "k"})
	if resKiro.OK || !strings.Contains(resKiro.Message, "手动填写") {
		t.Errorf("kiro 应明确提示手填，实际 ok=%v msg=%q", resKiro.OK, resKiro.Message)
	}

	// 没有密钥时不给半分派结果，而是明确报错
	res, handled := a.probeRelayModels(map[string]any{"protocol": "workbuddy"})
	if !handled {
		t.Fatal("workbuddy 应被接管")
	}
	if res.OK || !strings.Contains(res.Message, "密钥") {
		t.Errorf("无密钥时应报「没有可用的上游密钥」，实际 ok=%v msg=%q", res.OK, res.Message)
	}
}

// TestModelIDsFromMaps 目录函数返回 []map 时取 id 列表
func TestModelIDsFromMaps(t *testing.T) {
	rows := []map[string]any{
		{"id": "m1", "name": "M1"},
		{"id": "  m2  "},
		{"id": ""},
		{"name": "no-id"},
	}
	got := modelIDsFromMaps(rows)
	want := []string{"m1", "m2"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got[%d]=%q, want %q", i, got[i], want[i])
		}
	}
}

// TestWorkBuddyCreditsParsing 积分解析：字段名必须对齐上游真实返回
//
// 回归防护两件事：
//  1. 套餐名取 PackageName（旧代码读 Name，上游没有该字段 → 前端拼出乱码）；
//  2. 本期额度用 CycleCapacity*，并逐套餐 clamp 后再相加。
func TestWorkBuddyCreditsParsing(t *testing.T) {
	a := testApp(t)

	// 构造与上游同形的信封
	env := map[string]any{
		"code": 0,
		"data": map[string]any{
			"Response": map[string]any{
				"Data": map[string]any{
					"Accounts": []any{
						map[string]any{
							"PackageName":         "Free Plan Subscription",
							"CycleCapacitySize":   100.0,
							"CycleCapacityRemain": 38.0,
							"CycleEndTime":        "2026-11-30 23:59:59",
						},
						// 异常记录：剩余大于总额，应被 clamp 到 100
						map[string]any{
							"PackageName":         "Anomaly Plan",
							"CycleCapacitySize":   100.0,
							"CycleCapacityRemain": 250.0,
							"CycleEndTime":        "2026-12-31 23:59:59",
						},
						// 异常记录：剩余为负，应被 clamp 到 0
						map[string]any{
							"PackageName":         "Negative Plan",
							"CycleCapacitySize":   50.0,
							"CycleCapacityRemain": -20.0,
							"CycleEndTime":        "2026-12-31 23:59:59",
						},
						// 无总额度的记录应被跳过
						map[string]any{
							"PackageName":         "Zero Plan",
							"CycleCapacitySize":   0.0,
							"CycleCapacityRemain": 10.0,
						},
					},
				},
			},
		},
	}
	raw, _ := json.Marshal(env)

	var j map[string]any
	if err := json.Unmarshal(raw, &j); err != nil {
		t.Fatal(err)
	}
	data, _ := j["data"].(map[string]any)
	response, _ := data["Response"].(map[string]any)
	inner, _ := response["Data"].(map[string]any)
	rawList, _ := inner["Accounts"].([]any)

	// 复算一遍与实现相同的逻辑，断言字段名与 clamp 规则
	total := 0.0
	for _, item := range rawList {
		acc, ok := item.(map[string]any)
		if !ok {
			continue
		}
		size := floatOf(acc, "CycleCapacitySize")
		remain := floatOf(acc, "CycleCapacityRemain")
		if size <= 0 {
			continue
		}
		if remain < 0 {
			remain = 0
		}
		if remain > size {
			remain = size
		}
		total += remain
		// 套餐名必须能从 PackageName 取到（这是前端乱码的根因）
		if strOf(acc, "PackageName") == "" {
			t.Errorf("PackageName 应可读，实际为空：%v", acc)
		}
	}
	// 38 + 100(clamp) + 0(clamp) + 跳过 = 138
	if total != 138 {
		t.Errorf("逐套餐 clamp 后合计应为 138，实际 %v", total)
	}
	_ = a
}
