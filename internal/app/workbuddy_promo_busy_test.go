package app

import "testing"

// TestWorkBuddyAttachPromos 促销/档位标记要挂到对应模型上，disabled/无徽章条目跳过。
func TestWorkBuddyAttachPromos(t *testing.T) {
	holder := map[string]any{
		"modelPromotions": []any{
			map[string]any{"id": "p1", "modelIds": []any{"m1"}, "badge": map[string]any{"label": "限时免费"}, "priority": 200},
			map[string]any{"id": "p2", "modelIds": []any{"m1"}, "badge": map[string]any{"label": "已停"}, "enabled": false},
			map[string]any{"id": "p3", "modelIds": []any{"m1"}},
		},
		"modelTiers": []any{
			map[string]any{"id": "t1", "modelIds": []any{"m2"}, "badge": map[string]any{"label": "Pro"}, "priority": 100},
		},
	}
	items := []WorkBuddyModelItem{{ID: "m1"}, {ID: "m2"}, {ID: "m3"}}
	got := workbuddyAttachPromos(holder, items)
	if len(got[0].Promos) != 1 || got[0].Promos[0].Badge != "限时免费" || got[0].Promos[0].Source != "promotion" {
		t.Fatalf("m1 促销不对：%+v", got[0].Promos)
	}
	if len(got[1].Promos) != 1 || got[1].Promos[0].Source != "tier" {
		t.Fatalf("m2 档位不对：%+v", got[1].Promos)
	}
	if len(got[2].Promos) != 0 {
		t.Fatalf("m3 不该有促销：%+v", got[2].Promos)
	}
}

// TestWorkBuddyParseBusyLevels 负载解析：未知级别归一成 unknown，缺 model 的条目跳过。
func TestWorkBuddyParseBusyLevels(t *testing.T) {
	body := []byte(`{"data":[{"model":"m1","busy_level":"busy"},{"model":"m2","busy_level":"weird"},{"busy_level":"idle"}]}`)
	got := workbuddyParseBusyLevels(body)
	if got["m1"] != "busy" || got["m2"] != "unknown" {
		t.Fatalf("解析不对：%v", got)
	}
	if _, ok := got[""]; ok {
		t.Fatal("缺 model 的条目不该入表")
	}
}
