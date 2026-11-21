package app

import (
	"os"
	"testing"
)

// TestLiveUpstreamConnect 用真实源做一次连通测试（会真的调上游，消耗少量额度）
// 默认跳过，需设 LIVE_UPSTREAM=1 才执行
func TestLiveUpstreamConnect(t *testing.T) {
	if os.Getenv("LIVE_UPSTREAM") != "1" {
		t.Skip("set LIVE_UPSTREAM=1 to run (will call real upstream)")
	}
	a := testApp(t)
	srcs := a.SourcesEnabled()
	done := 0
	for _, src := range srcs {
		proto := strOf(src, "protocol")
		if proto != "openai" {
			continue // 只测标准 openai 协议
		}
		if done >= 2 {
			break
		}
		keys := a.SourceKeysEnabled(intOf(src, "id"))
		if len(keys) == 0 {
			continue
		}
		key := strOf(keys[0], "key_value")
		models := jsonStrings(strOf(src, "models"))
		if len(models) == 0 {
			continue
		}
		model := models[0]
		if model == "*" {
			continue
		}
		up, err := a.BuildRequest(src, key, map[string]any{
			"model":      model,
			"messages":   []any{map[string]any{"role": "user", "content": "hi"}},
			"max_tokens": 16,
		}, false)
		if err != nil {
			t.Logf("src=%d(%s) build error: %v", intOf(src, "id"), strOf(src, "name"), err)
			continue
		}
		res := a.ForwardOnce(src, up, false)
		if res.Err != nil {
			t.Logf("src=%d(%s) forward error: %v", intOf(src, "id"), strOf(src, "name"), res.Err)
			continue
		}
		t.Logf("src=%d(%s) model=%s → HTTP %d in %v, body %d bytes",
			intOf(src, "id"), strOf(src, "name"), model, res.HTTP, res.Duration, len(res.Body))
		if res.HTTP != 200 {
			t.Logf("  body: %.300s", string(res.Body))
		}
		done++
	}
	if done == 0 {
		t.Skip("no usable openai source/key for live test")
	}
}
