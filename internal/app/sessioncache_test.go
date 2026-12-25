// 会话本地缓存命中估算测试（2026-12-25）。
package app

import (
	"testing"
)

// TestSessionCacheEstimateFirstAndNext 首轮无基准 → 不估算；记录后下一轮按上一轮 prompt 估算。
func TestSessionCacheEstimateFirstAndNext(t *testing.T) {
	pool, cleanup := testRedis(t)
	defer cleanup()
	a := newTestApp(pool)

	const keyID, fp = 501, "scache-estimate-1"
	u1 := Usage{Prompt: 1000, Completion: 50, Total: 1050}
	got, src := a.ApplySessionCacheEstimate(keyID, fp, u1)
	if got.Cached != 0 || src != "" {
		t.Fatalf("首轮不应估算，得到 %+v src=%q", got, src)
	}
	a.SessionCacheRecord(keyID, fp, u1)

	u2 := Usage{Prompt: 1600, Completion: 80, Total: 1680}
	got, src = a.ApplySessionCacheEstimate(keyID, fp, u2)
	if got.Cached != 1000 || src != sessionCacheSourceEstimate {
		t.Fatalf("第二轮应按上一轮 1000 估算，得到 %+v src=%q", got, src)
	}
	if got.Prompt != 1600 || got.Completion != 80 {
		t.Fatalf("不应改写真实 prompt/completion：%+v", got)
	}
}

// TestSessionCacheEstimateClamps 上一轮 prompt 大于本次 prompt 时命中钳到 prompt。
func TestSessionCacheEstimateClamps(t *testing.T) {
	pool, cleanup := testRedis(t)
	defer cleanup()
	a := newTestApp(pool)

	const keyID, fp = 502, "scache-estimate-2"
	a.SessionCacheRecord(keyID, fp, Usage{Prompt: 5000})
	got, src := a.ApplySessionCacheEstimate(keyID, fp, Usage{Prompt: 800, Completion: 10})
	if got.Cached != 800 || src != sessionCacheSourceEstimate {
		t.Fatalf("命中应钳到本次 prompt=800，得到 %+v src=%q", got, src)
	}
}

// TestSessionCacheEstimateKeepsUpstream 上游已报缓存命中时不覆盖、不标来源。
func TestSessionCacheEstimateKeepsUpstream(t *testing.T) {
	pool, cleanup := testRedis(t)
	defer cleanup()
	a := newTestApp(pool)

	const keyID, fp = 503, "scache-estimate-3"
	a.SessionCacheRecord(keyID, fp, Usage{Prompt: 5000})
	u := Usage{Prompt: 1000, Completion: 20, Cached: 300}
	got, src := a.ApplySessionCacheEstimate(keyID, fp, u)
	if got.Cached != 300 || src != "" {
		t.Fatalf("上游已有命中应原样保留，得到 %+v src=%q", got, src)
	}
}

// TestSessionCacheIsolatedByClientKey 不同客户端密钥不能共享估算基准。
func TestSessionCacheIsolatedByClientKey(t *testing.T) {
	pool, cleanup := testRedis(t)
	defer cleanup()
	a := newTestApp(pool)

	const fp = "scache-estimate-4"
	a.SessionCacheRecord(601, fp, Usage{Prompt: 4000})
	got, src := a.ApplySessionCacheEstimate(602, fp, Usage{Prompt: 1000, Completion: 5})
	if got.Cached != 0 || src != "" {
		t.Fatalf("跨密钥会话不应互相命中，得到 %+v src=%q", got, src)
	}
}
