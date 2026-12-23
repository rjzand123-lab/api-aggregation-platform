// 无响应失败后的换号回归：坏账号短暂冷却，会话不再被它锁成唯一候选。
package app

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"aiapigo/internal/redisclient"
)

// newTimeoutTestApp 使用独立 Redis 前缀，结束时只清理本测试创建的键。
func newTimeoutTestApp(t *testing.T) *App {
	t.Helper()
	prefix := "test_timeout_failover:" + strconv.Itoa(os.Getpid()) + ":"
	pool := redisclient.Open(redisclient.Config{
		Host: "127.0.0.1", Port: 6379,
		Prefix: prefix,
	})
	if err := pool.Ping(); err != nil {
		pool.Close()
		t.Skipf("Redis 不可用（%v），跳过换号冷却测试", err)
	}
	t.Cleanup(func() {
		if keys, err := pool.ScanAll("*"); err == nil {
			for _, full := range keys {
				pool.Del(strings.TrimPrefix(full, prefix))
			}
		}
		pool.Close()
	})
	return &App{Redis: pool}
}

func TestNoResponseTimeoutLetsSessionTryAnotherKey(t *testing.T) {
	a := newTimeoutTestApp(t)
	const srcID = 66
	const boundKeyID = 991001
	const otherKeyID = 991002
	src := map[string]any{"id": srcID, "protocol": "openai"}
	bound := map[string]any{"id": boundKeyID, "note": "timeout-bound"}
	other := map[string]any{"id": otherKeyID, "note": "healthy-other"}

	at, outcome := a.classifyFailure(src, bound, &AttemptResult{HTTP: 0, Error: "context deadline exceeded"}, true)
	if outcome != outcomeFailed {
		t.Fatalf("无响应失败应继续换号，实际 outcome=%v", outcome)
	}
	if at == nil || at.HTTP != 0 {
		t.Fatalf("应保留无 HTTP 响应的失败结果，实际 %+v", at)
	}
	if !a.KeyCooldownActive(boundKeyID) {
		t.Fatal("无响应账号应进入短暂冷却，避免下一轮继续打它")
	}

	bctx := bindCtx{
		SourceID: srcID, Fingerprint: "timeout-failover-test", Affinity: true,
		BoundRoute: &SessionRoute{SourceID: srcID, KeyID: boundKeyID, MessageCount: 1},
	}
	cand := a.prepareKeyCandidates(src, []map[string]any{bound, other}, bctx)
	if cand.lockedKeyID != 0 {
		t.Fatalf("绑定账号冷却后不应再锁成唯一候选，实际 lockedKeyID=%d", cand.lockedKeyID)
	}
	if len(cand.shuffled) != 2 {
		t.Fatalf("本轮应保留两个候选，实际 %d", len(cand.shuffled))
	}
	if skip, _ := a.keySkippable(src, bound); skip == nil {
		t.Fatal("冷却中的原账号应被跳过")
	}
	if skip, _ := a.keySkippable(src, other); skip != nil {
		t.Fatalf("另一个账号应可尝试，实际被跳过: %+v", skip)
	}
}

func TestTimeoutFailoverActuallyCallsOtherKey(t *testing.T) {
	a := newTimeoutTestApp(t)
	useHeaderTimeoutClient(t, 80*time.Millisecond)
	// 伪造 trae 源需要真实凭据，这里直接打开「超时后追加换号」分支；
	// 「仅 Trae 生效」由 TestTraeHeaderTimeoutScope 覆盖。
	allowTimeoutFailover = func(_ map[string]any, stream bool) bool { return stream }
	t.Cleanup(func() { allowTimeoutFailover = useTraeHeaderTimeout })

	var badCalls, goodCalls atomic.Int32
	releaseBad := make(chan struct{})
	var releaseOnce sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("Authorization") {
		case "Bearer bad":
			badCalls.Add(1)
			select {
			case <-r.Context().Done():
			case <-releaseBad:
			}
		case "Bearer good":
			goodCalls.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":"ok"}}]}

`)
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
		default:
			http.Error(w, "unexpected test credential", http.StatusUnauthorized)
		}
	}))
	defer func() {
		releaseOnce.Do(func() { close(releaseBad) })
		srv.Close()
	}()

	const srcID = 67
	const badID, goodID = 992001, 992002
	// 用普通协议：trae 属私有协议，需要真实凭据，单测里无法构造。
	src := map[string]any{"id": srcID, "protocol": "openai", "base_url": srv.URL, "context_mode": 0}
	keys := []map[string]any{
		{"id": badID, "note": "bad", "key_value": "bad", "enabled": 1},
		{"id": goodID, "note": "good", "key_value": "good", "enabled": 1},
	}
	bctx := bindCtx{
		SourceID: srcID, Fingerprint: "timeout-end-to-end", Affinity: true,
		BoundRoute: &SessionRoute{SourceID: srcID, KeyID: badID, MessageCount: 1},
		MsgCount:   1, ClientModel: "deepseek-chat",
	}
	ctx := WithRiskRequest(context.Background(), RiskScope{SelfUse: true}, "")
	body := map[string]any{
		"model":    "deepseek-chat",
		"messages": []any{map[string]any{"role": "user", "content": "test"}},
	}
	start := time.Now()
	var lastFail *AttemptResult
	result := a.trySourceKeys(ctx, src, keys, body, true, "deepseek-chat", bctx, &lastFail, time.Time{})
	if result == nil || result.Result == nil {
		t.Fatalf("第二个账号应成功，实际失败: %+v", lastFail)
	}
	if result.SourceKey == nil || intOf(result.SourceKey, "id") != goodID {
		t.Fatalf("应使用第二个账号 %d，实际 %+v", goodID, result.SourceKey)
	}
	if result.Result.StreamBody != nil {
		_, _ = io.ReadAll(result.Result.StreamBody)
		_ = result.Result.StreamBody.Close()
	}
	if badCalls.Load() != 1 || goodCalls.Load() != 1 {
		t.Fatalf("两个账号应各请求一次，实际 bad=%d good=%d", badCalls.Load(), goodCalls.Load())
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("80ms 超时后的换号耗时 %s，额外等待未被跳过", elapsed)
	}
}
