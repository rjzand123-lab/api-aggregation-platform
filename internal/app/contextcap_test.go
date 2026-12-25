// ctxCapCache（本地 TTL + Redis 共享）专项测试。
package app

import (
	"encoding/json"
	"testing"
	"time"
)

// TestCtxCapTTLExpiry TTL 过期后本地缓存失效并重新查（无 DB 时返回零值）
func TestCtxCapTTLExpiry(t *testing.T) {
	ctxCapClearLocal()
	defer ctxCapClearLocal()
	oldNow := ctxCapNow
	defer func() { ctxCapNow = oldNow }()

	now := time.Unix(1_700_000_000, 0)
	ctxCapNow = func() time.Time { return now }

	a := &App{} // 无 DB、无 Redis：只走本地缓存
	key := ctxCapKey(1, "m1")
	ctxCapSet(key, CtxCapRecord{MaxOKChars: 100, MinFailChars: 500}, 300*time.Second)

	got := a.CtxCapLookup(1, "m1")
	if got.MaxOKChars != 100 || got.MinFailChars != 500 {
		t.Fatalf("TTL 内应命中本地缓存: %+v", got)
	}
	now = now.Add(301 * time.Second)
	got2 := a.CtxCapLookup(1, "m1")
	if got2.MaxOKChars != 0 || got2.MinFailChars != 0 {
		t.Fatalf("TTL 过期后应重新查（无 DB 返回零值），实际 %+v", got2)
	}
	ctxCapCache.mu.RLock()
	_, still := ctxCapCache.data[key]
	ctxCapCache.mu.RUnlock()
	if still {
		t.Fatal("过期项应被删除")
	}
}

// TestCtxCapRedisNilFallback Redis 为 nil 时回退本地缓存，不 panic
func TestCtxCapRedisNilFallback(t *testing.T) {
	ctxCapClearLocal()
	defer ctxCapClearLocal()
	a := &App{} // Redis == nil, DB == nil

	a.CtxCapRecordOK(7, "m-nil", 200)
	got := a.CtxCapLookup(7, "m-nil")
	if got.MaxOKChars != 200 {
		t.Fatalf("无 Redis/DB 时应回退本地缓存，MaxOKChars=%d", got.MaxOKChars)
	}
	a.CtxCapRecordFail(7, "m-nil", 900)
	got = a.CtxCapLookup(7, "m-nil")
	if got.MinFailChars != 900 {
		t.Fatalf("无 Redis/DB 时 Local Fail=%d", got.MinFailChars)
	}
	// 只上调不降 / 只下调不升
	a.CtxCapRecordOK(7, "m-nil", 100)
	got = a.CtxCapLookup(7, "m-nil")
	if got.MaxOKChars != 200 {
		t.Fatalf("RecordOK 不应下调: %d", got.MaxOKChars)
	}
	a.CtxCapRecordFail(7, "m-nil", 1200)
	got = a.CtxCapLookup(7, "m-nil")
	if got.MinFailChars != 900 {
		t.Fatalf("RecordFail 不应上调: %d", got.MinFailChars)
	}
}

// TestCtxCapMergePure 纯函数：只上调/只下调与零值边界
func TestCtxCapMergePure(t *testing.T) {
	rec := CtxCapRecord{MaxOKChars: 100, MinFailChars: 0}
	if rec = ctxCapMergeOK(rec, 50); rec.MaxOKChars != 100 {
		t.Fatalf("较小成功值不应下调: %d", rec.MaxOKChars)
	}
	if rec = ctxCapMergeOK(rec, 300); rec.MaxOKChars != 300 {
		t.Fatalf("较大成功值应上调: %d", rec.MaxOKChars)
	}
	if rec = ctxCapMergeFail(rec, 0); rec.MinFailChars != 0 {
		t.Fatalf("failChars<=0 应忽略: %d", rec.MinFailChars)
	}
	if rec = ctxCapMergeFail(rec, 900); rec.MinFailChars != 900 {
		t.Fatalf("首次失败值应写入: %d", rec.MinFailChars)
	}
	if rec = ctxCapMergeFail(rec, 1500); rec.MinFailChars != 900 {
		t.Fatalf("较大失败值不应上调: %d", rec.MinFailChars)
	}
	if rec = ctxCapMergeFail(rec, 400); rec.MinFailChars != 400 {
		t.Fatalf("较小失败值应下调: %d", rec.MinFailChars)
	}
}

// TestCtxCapRedisShared Redis 可用时多 App 实例共享；键格式与值结构正确
func TestCtxCapRedisShared(t *testing.T) {
	pool, cleanup := testRedis(t)
	defer cleanup()
	ctxCapClearLocal()
	defer ctxCapClearLocal()

	a1 := newTestApp(pool)
	a2 := newTestApp(pool)
	a1.CtxCapRecordOK(42, "shared-model", 1234)

	got := a2.CtxCapLookup(42, "shared-model")
	if got.MaxOKChars != 1234 {
		t.Fatalf("Redis 共享未生效: %+v", got)
	}
	raw, err := pool.Get(ctxCapRedisKey(42, "shared-model"))
	if err != nil || raw == "" {
		t.Fatalf("Redis 键不存在: %v %q", err, raw)
	}
	var v ctxCapRedisValue
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatalf("Redis 值解析失败: %v raw=%s", err, raw)
	}
	if v.MaxOKChars != 1234 || v.Version != ctxCapRedisVersion || v.UpdatedAt <= 0 {
		t.Fatalf("Redis 值异常: %+v", v)
	}
	// 失效后清本地，不再从 Redis 读到
	a2.CtxCapInvalidate(42, "shared-model")
	ctxCapClearLocal()
	if got := a2.CtxCapLookup(42, "shared-model"); got.MaxOKChars != 0 {
		t.Fatalf("失效后不应读到: %+v", got)
	}
}
