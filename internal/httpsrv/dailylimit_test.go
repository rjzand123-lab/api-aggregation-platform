// 密钥日限额（daily_limit）的回归测试。
//
// 事故（2026-11-22 修复）：handleChat 在请求开头检查 daily_limit
// （`ClientUsedToday(c.KeyID) >= daily`），但**请求链路上没有任何地方
// 向 rate_counters 写入 `ckey='client:<id>'` 的计数**。
//
// RateHit 此前只在 ThrottleFail（用户端动作节流）里被调用，与 API 请求无关。
// 于是计数器恒为 0，daily_limit 设成任何值都不生效 —— 形同虚设。
// 实测库中 `client:*` 计数器为 0 条，证实该缺陷。
//
// 另发现 Anthropic 端点 /v1/messages 完全漏了日限额检查，
// 同一把密钥走 /v1/messages 可以绕过 /v1/chat/completions 的限额。
//
// 修复：检查通过后立即 RateHit；两个端点口径统一。
package httpsrv

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"aiapigo/internal/app"
)

// makeClient 构造一个带指定 daily_limit 的测试密钥
func makeClient(keyID int, dailyLimit int) *app.Client {
	kt := 5
	return &app.Client{
		Key:     map[string]any{"id": keyID, "daily_limit": dailyLimit},
		KeyID:   keyID,
		KeyType: &kt,
	}
}

// chatRequest 构造一个最小可用的 chat 请求（只用于触发日限额检查，
// 不需要真正走到选源/转发 —— 日限额检查在链路最前面，不依赖后续逻辑）
func chatRequest() *http.Request {
	body := `{"model":"auto","messages":[{"role":"user","content":"hi"}]}`
	r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	return r
}

// TestDailyLimitCounterIsWritten 请求通过日限额检查后，计数必须真的写入 DB
func TestDailyLimitCounterIsWritten(t *testing.T) {
	s := testServer(t)

	keyID := 88001
	c := makeClient(keyID, 100)

	// 先清掉可能残留的计数
	period := s.App.Now().Format("2006-01-02")
	s.App.DB.Exec("DELETE FROM rate_counters WHERE ckey = ? AND period = ?", "client:"+itoa(keyID), period)
	defer s.App.DB.Exec("DELETE FROM rate_counters WHERE ckey = ?", "client:"+itoa(keyID))

	// 第一次请求：应通过检查（计数从 0 开始 < 100），并写入计数
	rec1 := httptest.NewRecorder()
	s.handleChat(rec1, chatRequest(), c, false)
	// 日限额检查在最前面，不会因选源失败而返回；只要没返回 429 即说明检查通过
	var resp1 map[string]any
	_ = json.Unmarshal(rec1.Body.Bytes(), &resp1)
	if resp1["error"] == "已达今日请求上限" {
		t.Fatal("第一次请求不应被日限额拦截")
	}

	// 校验 DB 里确实有计数
	row, err := s.App.DB.QueryRow(
		"SELECT count FROM rate_counters WHERE ckey = ? AND period = ?",
		"client:"+itoa(keyID), period)
	if err != nil || row == nil {
		t.Fatal("❌ 请求通过后未写入 client 计数器（daily_limit 形同虚设）")
	}
	got := intOfAny(row, "count")
	if got != 1 {
		t.Fatalf("第一次请求后计数应为 1，实际 %d", got)
	}

	// 第二次请求后计数应为 2
	rec2 := httptest.NewRecorder()
	s.handleChat(rec2, chatRequest(), c, false)
	row, _ = s.App.DB.QueryRow(
		"SELECT count FROM rate_counters WHERE ckey = ? AND period = ?",
		"client:"+itoa(keyID), period)
	if got := intOfAny(row, "count"); got != 2 {
		t.Fatalf("第二次请求后计数应为 2，实际 %d", got)
	}
}

// TestDailyLimitBlocksAtLimit 达到日限额后必须拒绝
func TestDailyLimitBlocksAtLimit(t *testing.T) {
	s := testServer(t)

	keyID := 88002
	c := makeClient(keyID, 2)

	period := s.App.Now().Format("2006-01-02")
	s.App.DB.Exec("DELETE FROM rate_counters WHERE ckey = ?", "client:"+itoa(keyID))
	defer s.App.DB.Exec("DELETE FROM rate_counters WHERE ckey = ?", "client:"+itoa(keyID))

	// 手动预置 2 条计数（模拟已用了 2 次）
	for i := 0; i < 2; i++ {
		s.App.RateHit("client:"+itoa(keyID), period)
	}
	if got := s.App.ClientUsedToday(keyID); got != 2 {
		t.Fatalf("预置计数应为 2，实际 %d", got)
	}

	// 第 3 次请求应被拦截
	rec := httptest.NewRecorder()
	s.handleChat(rec, chatRequest(), c, false)
	if rec.Code != 429 {
		t.Fatalf("达到限额后应返回 429，实际 %d（body=%s）", rec.Code, rec.Body.String())
	}
	var resp struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.Error.Message != "已达今日请求上限" {
		t.Errorf("错误信息应为「已达今日请求上限」，实际 %q", resp.Error.Message)
	}
}

// TestDailyLimitUnlimitedKeysNotCounted daily_limit=0（不限）不应产生计数
func TestDailyLimitUnlimitedKeysNotCounted(t *testing.T) {
	s := testServer(t)

	keyID := 88003
	c := makeClient(keyID, 0)

	s.App.DB.Exec("DELETE FROM rate_counters WHERE ckey = ?", "client:"+itoa(keyID))
	defer s.App.DB.Exec("DELETE FROM rate_counters WHERE ckey = ?", "client:"+itoa(keyID))

	rec := httptest.NewRecorder()
	s.handleChat(rec, chatRequest(), c, false)

	// daily_limit=0 时不应写入计数（节省 DB 写入）
	row, err := s.App.DB.QueryRow(
		"SELECT count FROM rate_counters WHERE ckey = ?", "client:"+itoa(keyID))
	if err == nil && row != nil {
		t.Errorf("daily_limit=0 的密钥不应写入计数，实际 count=%d", intOfAny(row, "count"))
	}
}

// TestAnthropicEndpointAlsoChecksDailyLimit Anthropic 端点必须有相同的日限额口径
func TestAnthropicEndpointAlsoChecksDailyLimit(t *testing.T) {
	s := testServer(t)

	keyID := 88004
	c := makeClient(keyID, 2)

	period := s.App.Now().Format("2006-01-02")
	s.App.DB.Exec("DELETE FROM rate_counters WHERE ckey = ?", "client:"+itoa(keyID))
	defer s.App.DB.Exec("DELETE FROM rate_counters WHERE ckey = ?", "client:"+itoa(keyID))

	for i := 0; i < 2; i++ {
		s.App.RateHit("client:"+itoa(keyID), period)
	}

	// 构造 Anthropic 请求
	body := `{"model":"auto","messages":[{"role":"user","content":"hi"}]}`
	r := httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")

	rec := httptest.NewRecorder()
	s.handleAnthropicMessages(rec, r, c)
	if rec.Code != 429 {
		t.Fatalf("Anthropic 端点达到日限额后应返回 429，实际 %d（body=%s）——"+
			"此前该端点漏了日限额检查，可绕过", rec.Code, rec.Body.String())
	}
}

// TestAnthropicEndpointCountsDailyLimit Anthropic 端点通过检查后也应计数
func TestAnthropicEndpointCountsDailyLimit(t *testing.T) {
	s := testServer(t)

	keyID := 88005
	c := makeClient(keyID, 100)

	period := s.App.Now().Format("2006-01-02")
	s.App.DB.Exec("DELETE FROM rate_counters WHERE ckey = ?", "client:"+itoa(keyID))
	defer s.App.DB.Exec("DELETE FROM rate_counters WHERE ckey = ?", "client:"+itoa(keyID))

	body := `{"model":"auto","messages":[{"role":"user","content":"hi"}]}`
	r := httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")

	rec := httptest.NewRecorder()
	s.handleAnthropicMessages(rec, r, c)

	row, err := s.App.DB.QueryRow(
		"SELECT count FROM rate_counters WHERE ckey = ? AND period = ?",
		"client:"+itoa(keyID), period)
	if err != nil || row == nil {
		t.Fatal("❌ Anthropic 端点通过检查后未写入计数")
	}
	if got := intOfAny(row, "count"); got != 1 {
		t.Fatalf("Anthropic 端点计数应为 1，实际 %d", got)
	}
}
