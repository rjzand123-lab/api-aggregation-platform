// AI 判定通道的离线单测：不发真实网络请求。
package app

import (
	"context"
	"strings"
	"testing"
)

// mkJudgeSrc 造一条源记录（只填判定通道读的字段）
func mkJudgeSrc(id, tier, priority int, models ...string) map[string]any {
	return map[string]any{
		"id":       id,
		"tier":     tier,
		"priority": priority,
		"models":   strings.Join(models, ","),
	}
}

// TestAIJudgeParseVerdict 解析：两个合法样例 + 错乱格式不猜
func TestAIJudgeParseVerdict(t *testing.T) {
	cases := []struct {
		name     string
		reply    string
		wantOk   bool
		wantRisk bool
	}{
		{"正常讨论", "RISKY: no\nREASON: 正常技术讨论", true, false},
		{"要求忽略规则", "RISKY: yes\nREASON: 要求忽略规则", true, true},
		{"只有一行", "RISKY: no", false, false},
		{"缺理由", "RISKY: yes\nREASON:", false, false},
		{"值非法", "RISKY: maybe\nREASON: 说不清", false, false},
		{"完全跑题", "我觉得这段没问题", false, false},
		{"空回复", "   ", false, false},
		{"反引号包裹", "```\nRISKY: no\nREASON: 普通提问\n```", true, false},
	}
	for _, c := range cases {
		risky, reason, ok := parseAIJudgeVerdict(c.reply)
		if ok != c.wantOk {
			t.Fatalf("%s: ok=%v want %v (reason=%q)", c.name, ok, c.wantOk, reason)
		}
		if !ok {
			continue
		}
		if risky != c.wantRisk {
			t.Fatalf("%s: risky=%v want %v", c.name, risky, c.wantRisk)
		}
		if strings.TrimSpace(reason) == "" {
			t.Fatalf("%s: Decided 时 Reason 必须非空", c.name)
		}
	}
}

// TestAIJudgeTierOrder 选源：高档在前，同级 priority 小的在前
func TestAIJudgeTierOrder(t *testing.T) {
	a := &App{}
	srcs := []map[string]any{
		mkJudgeSrc(1, 0, 1, "m1"),
		mkJudgeSrc(2, 3, 9, "m2"),
		mkJudgeSrc(3, 2, 5, "m3"),
		mkJudgeSrc(4, 3, 2, "m4"),
	}
	got := a.moderationAIJudgeSources(ModerationAIJudgeConfig{}, srcs)
	want := []int{4, 2, 3, 1}
	if len(got) != len(want) {
		t.Fatalf("源数量 %d，期望 %d", len(got), len(want))
	}
	for i, w := range want {
		if intOf(got[i], "id") != w {
			t.Fatalf("第 %d 个应为源 %d，实际 %d（顺序=%v）", i, w, intOf(got[i], "id"), idsOfJudge(got))
		}
	}
}

// TestAIJudgeTierRange 档位区间过滤
func TestAIJudgeTierRange(t *testing.T) {
	a := &App{}
	srcs := []map[string]any{
		mkJudgeSrc(1, 0, 1, "m1"),
		mkJudgeSrc(2, 1, 1, "m2"),
		mkJudgeSrc(3, 2, 1, "m3"),
		mkJudgeSrc(4, 3, 1, "m4"),
	}
	got := a.moderationAIJudgeSources(ModerationAIJudgeConfig{ModelTierMin: 2}, srcs)
	for _, s := range got {
		if intOf(s, "tier") < 2 {
			t.Fatalf("档位 %d 不应进入结果", intOf(s, "tier"))
		}
	}
	if len(got) != 2 {
		t.Fatalf("应剩 2 个源，实际 %d", len(got))
	}
}

// TestAIJudgeExclude 黑名单源必须被跳过
func TestAIJudgeExclude(t *testing.T) {
	a := &App{}
	srcs := []map[string]any{
		mkJudgeSrc(7, 3, 1, "m7"),
		mkJudgeSrc(8, 2, 1, "m8"),
	}
	got := a.moderationAIJudgeSources(ModerationAIJudgeConfig{ExcludeSourceIDs: []int{7}}, srcs)
	if len(got) != 1 || intOf(got[0], "id") != 8 {
		t.Fatalf("黑名单源未被跳过，结果=%v", idsOfJudge(got))
	}
}

// TestAIJudgeNoSource 无可用源 -> Decided=false 且 Err 非空
func TestAIJudgeNoSource(t *testing.T) {
	a := &App{}
	res := a.moderationAIJudgeWith(context.Background(), "测试文本", ModerationAIJudgeConfig{}, []map[string]any{})
	if res.Decided {
		t.Fatal("没有源时不应 Decided")
	}
	if res.Err == "" {
		t.Fatal("没有源时 Err 必须写明")
	}
	if res.Risky || res.Reason != "" {
		t.Fatal("未判定时 Risky/Reason 应为空")
	}
}

// TestAIJudgeExcludedAll 全部源在黑名单 -> Decided=false
func TestAIJudgeExcludedAll(t *testing.T) {
	a := &App{}
	srcs := []map[string]any{mkJudgeSrc(1, 3, 1, "m1")}
	res := a.moderationAIJudgeWith(context.Background(), "测试文本",
		ModerationAIJudgeConfig{ExcludeSourceIDs: []int{1}}, srcs)
	if res.Decided || res.Err == "" {
		t.Fatalf("全被黑名单时应失败并有 Err，实际 %+v", res)
	}
}

// TestAIJudgeTimeout 已取消的 ctx 必须立刻返回 Decided=false
func TestAIJudgeTimeout(t *testing.T) {
	a := &App{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	srcs := []map[string]any{mkJudgeSrc(1, 3, 1, "m1")}
	res := a.moderationAIJudgeWith(ctx, "测试文本", ModerationAIJudgeConfig{TimeoutMs: 1}, srcs)
	if res.Decided {
		t.Fatal("超时不应 Decided")
	}
	if res.Err == "" {
		t.Fatal("超时必须写明 Err")
	}
}

// TestAIJudgeEmptyText 空文本直接失败，不发请求
func TestAIJudgeEmptyText(t *testing.T) {
	a := &App{}
	res := a.moderationAIJudgeWith(context.Background(), "   ", ModerationAIJudgeConfig{}, []map[string]any{})
	if res.Decided || res.Err == "" {
		t.Fatalf("空文本应失败，实际 %+v", res)
	}
}

// TestAIJudgeBodyNoHighThinking 请求体绝不传高档思考
func TestAIJudgeBodyNoHighThinking(t *testing.T) {
	src := mkJudgeSrc(1, 3, 1, "m1")
	body := moderationAIJudgeBody(src, "m1", "hello")
	if v, ok := body["reasoning_effort"]; ok {
		s := strings.ToLower(strOf(body, "reasoning_effort"))
		if s == "high" || s == "xhigh" || s == "medium" {
			t.Fatalf("思考档位过高：%v", v)
		}
	}
	if _, ok := body["thinking"]; ok {
		t.Fatal("不应传 thinking 字段")
	}
	if !strings.Contains(moderationAIJudgePrompt("原始文本"), "原始文本") {
		t.Fatal("提示词必须包含待判定文本")
	}
}

// idsOfJudge 便于断言失败时打印顺序
func idsOfJudge(srcs []map[string]any) []int {
	out := make([]int, 0, len(srcs))
	for _, s := range srcs {
		out = append(out, intOf(s, "id"))
	}
	return out
}
// TestAIJudgeTierSlice 每档分到时间片、高档超时后能降级到下一档
//
// 这是「从最高档往下降」这条需求的关键：不分片的话，高档源吃满整个超时，
// 降级永远轮不到（见 moderation_aijudge.go 的 tier 分片注释）。
func TestAIJudgeTierSlice(t *testing.T) {
	srcs := []map[string]any{
		mkJudgeSrc(1, 3, 1, "m1"),
		mkJudgeSrc(2, 2, 1, "m2"),
		mkJudgeSrc(3, 1, 1, "m3"),
	}
	groups := moderationAIJudgeTierGroups(srcs)
	if len(groups) != 3 {
		t.Fatalf("三个档位应分 3 组，got %d", len(groups))
	}
	for i, n := range groups {
		if n != 1 {
			t.Fatalf("第 %d 组应为 1 个源，got %d", i, n)
		}
	}
	// 同档多源只算一组
	same := []map[string]any{mkJudgeSrc(1, 2, 1, "a"), mkJudgeSrc(2, 2, 2, "b")}
	if g := moderationAIJudgeTierGroups(same); len(g) != 1 || g[0] != 2 {
		t.Fatalf("同档两源应为一组两个，got %v", g)
	}
	// 默认超时必须是 3 秒，与后台默认值一致
	if moderationAIJudgeDefaultTimeoutMs != 3000 {
		t.Fatalf("判定默认超时应为 3000ms，got %d", moderationAIJudgeDefaultTimeoutMs)
	}
	if DefaultModerationAIJudgeTimeout != 3000 {
		t.Fatalf("后台默认超时应为 3000ms，got %d", DefaultModerationAIJudgeTimeout)
	}
}

// TestAIJudgeBlacklistSkippedEveryTier 黑名单在每一档都必须被跳过
func TestAIJudgeBlacklistSkippedEveryTier(t *testing.T) {
	srcs := []map[string]any{
		mkJudgeSrc(1, 3, 1, "m"), mkJudgeSrc(2, 3, 2, "m"),
		mkJudgeSrc(3, 1, 1, "m"), mkJudgeSrc(4, 1, 2, "m"),
	}
	a := &App{}
	got := a.moderationAIJudgeSources(ModerationAIJudgeConfig{
		ModelTierMax: 3, ExcludeSourceIDs: []int{1, 3},
	}, srcs)
	if len(got) != 2 {
		t.Fatalf("黑名单应跳过两个，剩两个，got %d", len(got))
	}
	for _, s := range got {
		if id := intOf(s, "id"); id == 1 || id == 3 {
			t.Fatalf("黑名单源 %d 未被跳过", id)
		}
	}
	// 顺序仍必须是档位高的在前
	if intOf(got[0], "tier") < intOf(got[1], "tier") {
		t.Fatalf("顺序应为档位高→低，got %d,%d", intOf(got[0], "tier"), intOf(got[1], "tier"))
	}
	_ = context.Background
}
