// 阶段 7 T7.15：调试日志注入防护测试。
//
// 断言：用户可控文本里的 \n / \r / \u2028 / \u2029 / 控制字符落盘前被转义，
// 一条日志永远只占一行（不能伪造「多出一条日志」），且 JSON 里不能注入
// 额外字段（不能伪造 level/screen/action 等结构化字段）。
package httpsrv

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"aiapigo/internal/app"
)

// debugTestServer 构造带可写 RuntimeDir 的测试服务（debug.log 落 t.TempDir）。
func debugTestServer(t *testing.T) *Server {
	t.Helper()
	s := testAuthServer(t)
	root := t.TempDir()
	old := s.App.Cfg.RuntimeDir
	s.App.Cfg.RuntimeDir = root
	t.Cleanup(func() {
		s.debugMu.Lock()
		defer s.debugMu.Unlock()
		s.closeDebugFileLocked()
		s.App.Cfg.RuntimeDir = old
	})
	return s
}

// readDebugLogLines 读 debug.log 并按行切分（每行必须是一条完整 JSON）。
func readDebugLogLines(t *testing.T, s *Server) []string {
	t.Helper()
	b, err := os.ReadFile(s.debugLogPath())
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatalf("读 debug.log 失败：%v", err)
	}
	text := strings.TrimRight(string(b), "\n")
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

// TestAppendDebugLogInjectionSingleLine 含 \n/\r/\u2028 的注入 payload 落盘为单行。
func TestAppendDebugLogInjectionSingleLine(t *testing.T) {
	s := debugTestServer(t)
	payload := "boom\r\n{\"level\":\"CRITICAL\",\"action\":\"forged\"}\nnext\u2028line\u2029end"
	s.AppendDebugLog(DebugLogEntry{
		Level:  "ERROR",
		Screen: "api_sources",
		Action: "route:x",
		Msg:    payload,
		Raw:    payload,
		Stack:  "stack line1\nstack line2",
	})
	lines := readDebugLogLines(t, s)
	if len(lines) != 1 {
		t.Fatalf("一条日志应为一行，实际 %d 行：%v", len(lines), lines)
	}
	var got DebugLogEntry
	if err := json.Unmarshal([]byte(lines[0]), &got); err != nil {
		t.Fatalf("日志行不是合法 JSON：%v, line=%q", err, lines[0])
	}
	if got.Level != "ERROR" || got.Action != "route:x" {
		t.Fatalf("结构化字段被注入改写：%+v", got)
	}
	if strings.ContainsAny(got.Msg, "\n\r\u2028\u2029") {
		t.Fatalf("msg 仍含裸控制字符：%q", got.Msg)
	}
	if !strings.Contains(got.Msg, `\r\n`) || !strings.Contains(got.Msg, `\u2028`) || !strings.Contains(got.Msg, `\u2029`) {
		t.Fatalf("控制字符应输出为可见转义：%q", got.Msg)
	}
	// 伪造字段：原始 payload 里的 \"level\" 只能作为 msg 文本里的转义字符出现
	if strings.Count(lines[0], `"level"`) != 1 {
		t.Fatalf("日志行出现多个 level 字段（伪造成功）：%s", lines[0])
	}
}

// TestAppendDebugLogNoFieldConfusion JSON 注入 payload 不能新增顶层字段。
func TestAppendDebugLogNoFieldConfusion(t *testing.T) {
	s := debugTestServer(t)
	evilMsg := "\", \"level\":\"CRITICAL\",\"action\":\"evil\",\"status\":200,\"x\":"
	evilPath := "/api/user?x=1\",\"level\":\"CRITICAL\""
	s.AppendDebugLog(DebugLogEntry{Level: "ERROR", Msg: evilMsg, Path: evilPath})
	lines := readDebugLogLines(t, s)
	if len(lines) != 1 {
		t.Fatalf("应只有一行，实际 %d", len(lines))
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &raw); err != nil {
		t.Fatalf("日志行不是合法 JSON：%v", err)
	}
	if raw["level"] != "ERROR" {
		t.Fatalf("level 被注入改写：%v", raw["level"])
	}
	// 顶层 action 是本条日志自己填的空值，不是注入的 evil
	if raw["action"] == "evil" {
		t.Fatalf("顶层 action 被注入改成 evil：%v", raw["action"])
	}
	allowed := map[string]bool{"time": true, "level": true, "screen": true, "action": true, "method": true,
		"path": true, "status": true, "msg": true, "raw": true, "stack": true}
	for k := range raw {
		if !allowed[k] {
			t.Fatalf("日志行出现未预期顶层字段 %q：%s", k, lines[0])
		}
	}
}

// TestAppendDebugLogRedactsSecrets 密钥/Authorization/密码字段落盘前脱敏。
func TestAppendDebugLogRedactsSecrets(t *testing.T) {
	s := debugTestServer(t)
	s.AppendDebugLog(DebugLogEntry{
		Level: "ERROR",
		Msg:   "Authorization: Bearer sk-1234567890abcdefgh password=hunter2",
		Raw:   "https://host/p?token=SECRET123",
	})
	lines := readDebugLogLines(t, s)
	if len(lines) != 1 {
		t.Fatalf("应只有一行，实际 %d", len(lines))
	}
	for _, leak := range []string{"sk-1234567890abcdefgh", "hunter2", "SECRET123"} {
		if strings.Contains(lines[0], leak) {
			t.Fatalf("debug.log 泄露 %q：%s", leak, lines[0])
		}
	}
}

// TestAppendDebugLogFieldTruncation 超长字段按字段上限截断（防止一条日志撑爆文件）。
func TestAppendDebugLogFieldTruncation(t *testing.T) {
	s := debugTestServer(t)
	long := strings.Repeat("a", 10000)
	s.AppendDebugLog(DebugLogEntry{
		Level: "ERROR",
		Msg:   long,
		Raw:   long,
		Stack: long,
	})
	lines := readDebugLogLines(t, s)
	if len(lines) != 1 {
		t.Fatalf("应只有一行，实际 %d", len(lines))
	}
	var got DebugLogEntry
	if err := json.Unmarshal([]byte(lines[0]), &got); err != nil {
		t.Fatalf("非法 JSON：%v", err)
	}
	if len(got.Msg) > 500+4 || len(got.Raw) > 4096+4 || len(got.Stack) > 4000+4 {
		t.Fatalf("字段未按上限截断：msg=%d raw=%d stack=%d", len(got.Msg), len(got.Raw), len(got.Stack))
	}
}

// TestUserDebugEndpointsSanitize 两个用户调试入口：注入/密钥不能落到 debug.log。
func TestUserDebugEndpointsSanitize(t *testing.T) {
	s := debugTestServer(t)
	body := `{"msg":"boom\n{\"level\":\"CRITICAL\"} Authorization: Bearer secret-token-1234567890",` +
		`"screen":"api_sources","path":"/api/user?token=SECRET123","raw":"sk-1234567890abcdefgh","stack":"a\nb"}`
	rec := postUserDebug(t, s, "/api/user?route=debug_report", body)
	if rec.Code != 200 {
		t.Fatalf("debug_report 应 200，got %d body=%s", rec.Code, rec.Body.String())
	}
	rec2 := postUserDebug(t, s, "/api/user?route=debug_logic", body)
	if rec2.Code != 200 {
		t.Fatalf("debug_logic 应 200，got %d body=%s", rec2.Code, rec2.Body.String())
	}
	lines := readDebugLogLines(t, s)
	if len(lines) == 0 {
		t.Fatal("debug.log 未写入调试入口日志")
	}
	for _, line := range lines {
		var raw map[string]any
		if err := json.Unmarshal([]byte(line), &raw); err != nil {
			t.Fatalf("日志行不是合法 JSON：%v", err)
		}
		if raw["level"] == "CRITICAL" {
			t.Fatalf("调试入口日志被注入伪造 level：%s", line)
		}
		for _, leak := range []string{"secret-token-1234567890", "SECRET123", "sk-1234567890abcdefgh"} {
			if strings.Contains(line, leak) {
				t.Fatalf("调试入口日志泄露 %q：%s", leak, line)
			}
		}
	}
}

// TestUserDebugRejectsControlOnlyMsg 只有控制字符的 msg 清洗后为空，应被判缺少 msg。
func TestUserDebugRejectsControlOnlyMsg(t *testing.T) {
	s := debugTestServer(t)
	// 节流计数是包级变量（同一进程内所有测试共享），先清零再由本用例独占。
	userDebugLogicCount.Store(0)
	rec := postUserDebug(t, s, "/api/user?route=debug_report", `{"msg":"\r\n\t\u2028"}`)
	if rec.Code != 400 {
		t.Fatalf("只含控制字符的 msg 应 400，got %d body=%s", rec.Code, rec.Body.String())
	}
	// 测试按顺序跑：若上面的限流行已把计数推到 120，这里的 debug_logic 会被节流
	// 直接回 200 而不校验 msg——先重置计数，避免测试互相影响。
	userDebugLogicCount.Store(0)
	rec2 := postUserDebug(t, s, "/api/user?route=debug_logic", `{"msg":"\r\n\t\u2028"}`)
	if rec2.Code != 400 {
		t.Fatalf("debug_logic 只含控制字符的 msg 应 400，got %d body=%s", rec2.Code, rec2.Body.String())
	}
}

// TestSanitizeDebugLogEntryTimeDefault 服务端补全 Time，不走用户输入。
func TestSanitizeDebugLogEntryTimeDefault(t *testing.T) {
	e := sanitizeDebugLogEntry(DebugLogEntry{
		Time:  "",
		Level: "ERROR",
		Msg:   "x",
	})
	if e.Time != "" {
		t.Fatalf("sanitizeDebugLogEntry 不应生成 Time（由 AppendDebugLog 赋值）：%q", e.Time)
	}
	if e.Msg != "x" {
		t.Fatalf("普通 msg 不应被改写：%q", e.Msg)
	}
	_ = app.SanitizeLogText
}

// postUserDebug 直接构造 POST 请求调用用户调试入口（绕过会话：处理器本身是
// 纯日志写入函数，不依赖鉴权；这里测的是清洗与落盘行为）。
func postUserDebug(t *testing.T, s *Server, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	userDebugLogicCount.Store(0) // debug_logic 的包级节流计数：用例独占，避免互相影响
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	if strings.Contains(path, "debug_report") {
		s.userDebugReport(rec, req)
	} else {
		s.userDebugLogic(rec, req)
	}
	return rec
}
