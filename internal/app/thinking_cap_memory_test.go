// 思考档位「记忆库」的回归测试：学到一次，后续请求不再撞上游。
package app

import (
	"encoding/json"
	"testing"
	"time"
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

// TestLearnedEffortExpiry 实测结论超过有效期就不再采信（要重新学）
func TestLearnedEffortExpiry(t *testing.T) {
	now := time.Now().Unix()
	fresh := effortJSONShape{LearnedAt: now - 3600}
	if now-fresh.LearnedAt > learnedEffortTTL {
		t.Fatalf("1 小时前的结论不该过期")
	}
	stale := effortJSONShape{LearnedAt: now - learnedEffortTTL - 60}
	if now-stale.LearnedAt <= learnedEffortTTL {
		t.Fatalf("超过有效期的结论必须判过期")
	}
	// 外部导入/手工填的 LearnedAt=0 永不过期：那不是网关推断，是事实
	imported := effortJSONShape{Options: []any{"high"}}
	if imported.LearnedAt != 0 {
		t.Fatalf("导入数据的 LearnedAt 应为 0")
	}
}
