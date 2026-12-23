// 思考档位「记忆库」的回归测试：学到一次就永久记住，不再重复打上游。
package app

import (
	"encoding/json"
	"testing"
)

// TestEffortJSONCarriesLearned 落库的形状要能带回学习时间与能否关闭
func TestEffortJSONCarriesLearned(t *testing.T) {
	var shape effortJSONShape
	raw := `{"options":["low","medium"],"learned_at":1700000000,"can_disable":false}`
	if err := json.Unmarshal([]byte(raw), &shape); err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if shape.LearnedAt != 1700000000 {
		t.Fatalf("学习时间没读出来: %d", shape.LearnedAt)
	}
	if shape.CanDisable == nil || *shape.CanDisable {
		t.Fatalf("can_disable=false 应读成明确的 false，得到 %v", shape.CanDisable)
	}
	// 缺这个字段 = 没测过，必须读成 nil 而不是 false
	var plain effortJSONShape
	if err := json.Unmarshal([]byte(`{"options":["high"]}`), &plain); err != nil {
		t.Fatal(err)
	}
	if plain.CanDisable != nil {
		t.Fatalf("没测过时 can_disable 必须是 nil，得到 %v", *plain.CanDisable)
	}
}

// TestLearnedEffortNeverExpires 学到的结论不因年龄失效
func TestLearnedEffortNeverExpires(t *testing.T) {
	// 一年前学到的结论照样要能读出来：需求方口径是「学一次就永久记住」，
	// 上游真改了会在下一次请求被拒时由 rememberEffortRejection 覆盖。
	old := `{"options":["low","high"],"learned_at":1000000000,"can_disable":false}`
	var shape effortJSONShape
	if err := json.Unmarshal([]byte(old), &shape); err != nil {
		t.Fatal(err)
	}
	if len(shape.Options) != 2 {
		t.Fatalf("档位声明不该因年龄丢失: %v", shape.Options)
	}
	if shape.CanDisable == nil || *shape.CanDisable {
		t.Fatalf("学到的「关不掉」必须一直生效")
	}
	// 外部导入/手工填的 LearnedAt=0 同样有效，只是没有学习时间
	imported := effortJSONShape{Options: []any{"high"}}
	if imported.LearnedAt != 0 {
		t.Fatalf("导入数据的 LearnedAt 应为 0")
	}
}
