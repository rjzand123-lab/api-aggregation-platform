// 续期水位回归测试：同组合成功必须推进 message_count / last_success_at，
// 且只能前进不能倒退；组合不符时整次更新不得落盘。
//
// 所有键仍走 testRedis 的 test_session_route:{pid}: 前缀隔离。
package app

import (
	"sync"
	"testing"
	"time"
)

var watermarkBase = time.Unix(1800000000, 0)

func createWatermarkRoute(t *testing.T, a *App, fp string, msg int) *SessionRoute {
	t.Helper()
	r := newSessionRoute(79, 741, msg, "old-model", watermarkBase)
	if !a.SessionRouteCreate(1, fp, r, 60) {
		t.Fatal("创建绑定失败")
	}
	got := a.SessionRouteLoad(1, fp)
	if !got.Valid() {
		t.Fatalf("绑定读取无效：%+v", got)
	}
	return got
}

func TestRedisRefreshAdvancesWatermark(t *testing.T) {
	pool, cleanup := testRedis(t)
	defer cleanup()
	a := newTestApp(pool)

	const fp = "watermark-advance"
	before := createWatermarkRoute(t, a, fp, 10)
	now := watermarkBase.Add(60 * time.Second)

	if !a.SessionRouteRefresh(1, fp, before, 14, "deepseek-v4", now, 120) {
		t.Fatal("同组合续期应成功")
	}
	after := a.SessionRouteLoad(1, fp)
	if after.MessageCount != 14 {
		t.Fatalf("message_count 应推进到 14，实际 %d", after.MessageCount)
	}
	if after.LastSuccessAt != now.Unix() {
		t.Fatalf("last_success_at 应推进到 %d，实际 %d", now.Unix(), after.LastSuccessAt)
	}
	if after.LastModel != "deepseek-v4" {
		t.Fatalf("last_model 应更新，实际 %q", after.LastModel)
	}
	if after.Generation != before.Generation || after.BoundAt != before.BoundAt {
		t.Fatalf("generation/bound_at 不应变：gen %d→%d bound %d→%d",
			before.Generation, after.Generation, before.BoundAt, after.BoundAt)
	}
	if after.SourceID != before.SourceID || after.KeyID != before.KeyID {
		t.Fatalf("组合不应变：(%d,%d)→(%d,%d)",
			before.SourceID, before.KeyID, after.SourceID, after.KeyID)
	}
}

func TestRedisRefreshWatermarkNeverRegresses(t *testing.T) {
	pool, cleanup := testRedis(t)
	defer cleanup()
	a := newTestApp(pool)

	const fp = "watermark-max"
	before := createWatermarkRoute(t, a, fp, 10)

	// 慢请求：消息数更小、成功时间更早，且不带模型 → 两个水位都不得倒退
	stale := watermarkBase.Add(-120 * time.Second)
	if !a.SessionRouteRefresh(1, fp, before, 7, "", stale, 120) {
		t.Fatal("同组合续期应成功")
	}
	after := a.SessionRouteLoad(1, fp)
	if after.MessageCount != 10 {
		t.Fatalf("小消息数不得写小水位：期望 10，实际 %d", after.MessageCount)
	}
	if after.LastSuccessAt != before.LastSuccessAt {
		t.Fatalf("较早成功时间不得写小水位：期望 %d，实际 %d",
			before.LastSuccessAt, after.LastSuccessAt)
	}

	// 两个水位独立取 max：消息数更大但时间更早 → 只推进消息数
	if !a.SessionRouteRefresh(1, fp, before, 20, "m2", stale, 120) {
		t.Fatal("较大消息数续期应成功")
	}
	// 时间更新但消息数更小 → 只推进成功时间，且空模型不清空 last_model
	newer := watermarkBase.Add(30 * time.Second)
	if !a.SessionRouteRefresh(1, fp, before, 15, "", newer, 120) {
		t.Fatal("较新成功时间续期应成功")
	}
	final := a.SessionRouteLoad(1, fp)
	if final.MessageCount != 20 || final.LastSuccessAt != newer.Unix() {
		t.Fatalf("两个水位应分别保持 max：msg=%d success=%d", final.MessageCount, final.LastSuccessAt)
	}
	if final.LastModel != "m2" {
		t.Fatalf("空模型不应清空 last_model，实际 %q", final.LastModel)
	}
}

func TestRedisRefreshWrongComboChangesNothing(t *testing.T) {
	pool, cleanup := testRedis(t)
	defer cleanup()
	a := newTestApp(pool)

	const fp = "watermark-wrong-combo"
	cur := createWatermarkRoute(t, a, fp, 10)
	key := SessionRouteKey(1, fp)
	rawBefore, err := pool.Get(key)
	if err != nil {
		t.Fatalf("读原始 JSON 失败：%v", err)
	}

	wrong := &SessionRoute{SourceID: cur.SourceID, KeyID: cur.KeyID + 1}
	if a.SessionRouteRefresh(1, fp, wrong, 99, "hijack",
		watermarkBase.Add(3600*time.Second), 120) {
		t.Fatal("组合不符时必须返回 0/false")
	}
	rawAfter, err := pool.Get(key)
	if err != nil {
		t.Fatalf("读原始 JSON 失败：%v", err)
	}
	if rawAfter != rawBefore {
		t.Fatalf("组合不符时不得改任何字段\nbefore=%s\nafter =%s", rawBefore, rawAfter)
	}
}

func TestRedisRefreshLegacyJSONMissingWatermark(t *testing.T) {
	pool, cleanup := testRedis(t)
	defer cleanup()
	a := newTestApp(pool)

	const fp = "watermark-legacy-json"
	// 老 JSON：没有 message_count / last_success_at / last_model。
	raw := `{"version":1,"generation":3,"source_id":79,"key_id":741,"bound_at":1700000000}`
	if err := pool.SetEX(SessionRouteKey(1, fp), 60, raw); err != nil {
		t.Fatalf("写老格式 JSON 失败：%v", err)
	}
	loaded := a.SessionRouteLoad(1, fp)
	if loaded == nil {
		t.Fatal("缺少新字段的老 JSON 应能正常读取")
	}
	if loaded.MessageCount != 0 || loaded.LastSuccessAt != 0 {
		t.Fatalf("缺失字段应解码为零值：%+v", loaded)
	}

	now := watermarkBase.Add(10 * time.Second)
	if !a.SessionRouteRefresh(1, fp, loaded, 5, "m", now, 120) {
		t.Fatal("老数据续期应成功（缺失字段按 0 处理）")
	}
	after := a.SessionRouteLoad(1, fp)
	if after.MessageCount != 5 || after.LastSuccessAt != now.Unix() {
		t.Fatalf("老数据水位应从 0 推进：msg=%d success=%d",
			after.MessageCount, after.LastSuccessAt)
	}
	if after.Generation != 3 || after.BoundAt != 1700000000 {
		t.Fatalf("老数据的 generation/bound_at 不应变：gen=%d bound=%d",
			after.Generation, after.BoundAt)
	}
}

func TestRedisRefreshConcurrentWatermarkMax(t *testing.T) {
	pool, cleanup := testRedis(t)
	defer cleanup()
	a := newTestApp(pool)

	const fp = "watermark-concurrent"
	cur := createWatermarkRoute(t, a, fp, 0)

	const workers = 8
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 1; i <= workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			<-start
			ts := watermarkBase.Add(time.Duration(n) * time.Second)
			a.SessionRouteRefresh(1, fp, cur, n, "", ts, 120)
		}(i)
	}
	close(start)
	wg.Wait()

	final := a.SessionRouteLoad(1, fp)
	if final.MessageCount != workers {
		t.Fatalf("并发续期后 message_count 应为最大值 %d，实际 %d", workers, final.MessageCount)
	}
	if final.LastSuccessAt != watermarkBase.Add(workers*time.Second).Unix() {
		t.Fatalf("并发续期后 last_success_at 应为最大值，实际 %d", final.LastSuccessAt)
	}
	if final.Generation != cur.Generation || final.KeyID != cur.KeyID {
		t.Fatalf("并发续期不应改 generation/组合：%+v", final)
	}
}
