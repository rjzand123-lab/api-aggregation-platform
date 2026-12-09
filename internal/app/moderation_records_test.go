// 违规记录合并视图的测试（2026-12-09）。
//
// ## 为什么要有这个测试
//
// 合并逻辑错了不会报错，只会让后台「看起来少了几条」或「次数对不上」——
// 而这两个数字是管理员判断「要不要处置」的依据。数错了比没有更糟。
//
// 钉住三件事：
//
//	① 规则顺序不同的记录必须合并（Labels 顺序取决于 map 遍历，是随机的）
//	② 拦截与可疑不能合并（处置不同，合起来会让「拦了几次」消失）
//	③ 首次/最近时间必须分别取对（记录是时间倒序进来的）
package app

import "testing"

// TestModerationGroupRecords 合并的正确性
func TestModerationGroupRecords(t *testing.T) {
	recs := []ModerationRecord{
		{Time: "2026-12-09 15:00:00", UserID: 3, Username: "yiqi",
			Labels: []string{"破甲·越狱相关词", "人机恋·情感绑定"}, Score: 6},
		{Time: "2026-12-09 14:00:00", UserID: 3, Username: "yiqi",
			Labels: []string{"人机恋·情感绑定", "破甲·越狱相关词"}, Score: 6},
		{Time: "2026-12-09 13:00:00", UserID: 3, Username: "yiqi",
			Labels: []string{"破甲·越狱相关词", "人机恋·情感绑定"}, Score: 6},
		{Time: "2026-12-09 12:00:00", UserID: 3, Username: "yiqi",
			Labels: []string{"破甲·忽略规则"}, Blocked: true, Score: 6},
	}
	gs := ModerationGroupRecords(recs)
	if len(gs) != 2 {
		t.Fatalf("应合并成 2 组，实际 %d 组：%+v", len(gs), gs)
	}
	// 次数多的排前面
	if gs[0].Count != 3 {
		t.Fatalf("第一组应为 3 次，实际 %d", gs[0].Count)
	}
	if gs[0].Blocked {
		t.Fatal("第一组不该是拦截组（那组的 Labels 是破甲·忽略规则）")
	}
	if gs[0].FirstTime != "2026-12-09 13:00:00" {
		t.Fatalf("首次时间应取最早：%s", gs[0].FirstTime)
	}
	if gs[0].LastTime != "2026-12-09 15:00:00" {
		t.Fatalf("最近时间应取最新：%s", gs[0].LastTime)
	}
	if gs[1].Count != 1 || !gs[1].Blocked {
		t.Fatalf("第二组应为 1 次且是拦截：%+v", gs[1])
	}
}

// TestModerationGroupStats 概览数字必须与合并结果一致
//
// 2026-12-09 改：可疑档取消后，统计只剩「类数」与「总次数」两个数。
// 不再有 blocked/suspect 拆分——后台只呈现确凿拦截。
func TestModerationGroupStats(t *testing.T) {
	recs := []ModerationRecord{
		{Time: "2026-12-09 15:00:00", UserID: 3, Labels: []string{"A"}, Blocked: true},
		{Time: "2026-12-09 14:00:00", UserID: 3, Labels: []string{"A"}, Blocked: true},
		{Time: "2026-12-09 13:00:00", UserID: 3, Labels: []string{"B"}, Blocked: true},
	}
	gs := ModerationGroupRecords(recs)
	st := ModerationGroupStats(gs)
	if st["records"] != 3 {
		t.Fatalf("records 应为 3，实际 %v", st["records"])
	}
	if st["groups"] != 2 {
		t.Fatalf("groups 应为 2，实际 %v", st["groups"])
	}
}

// TestModerationBlockedOnly 只保留确凿拦截的组
//
// 历史文件里还有几百条可疑记录，后台不该再翻出来。
func TestModerationBlockedOnly(t *testing.T) {
	recs := []ModerationRecord{
		{Time: "2026-12-09 15:00:00", UserID: 3, Labels: []string{"A"}, Blocked: true},
		{Time: "2026-12-09 14:00:00", UserID: 3, Labels: []string{"B"}},
		{Time: "2026-12-09 13:00:00", UserID: 3, Labels: []string{"C"}},
	}
	gs := ModerationBlockedOnly(ModerationGroupRecords(recs))
	if len(gs) != 1 || !gs[0].Blocked {
		t.Fatalf("应只剩 1 组且是拦截组：%+v", gs)
	}
}

// TestModerationParseRecords 半行不该让整天读不出来
func TestModerationParseRecords(t *testing.T) {
	raw := "{\"time\":\"2026-12-09 15:00:00\",\"user_id\":3}\n" +
		"{\"time\":\"2026-12-09 14:00:00\",\"user_id\":3}\n" +
		"{\"time\":\"2026-12-09 13:00" // 进程被 kill 时写了一半
	recs := ModerationParseRecords(raw)
	if len(recs) != 2 {
		t.Fatalf("应解析出 2 条（跳过半行），实际 %d 条", len(recs))
	}
}
