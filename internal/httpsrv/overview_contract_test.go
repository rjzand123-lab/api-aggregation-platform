// 用户概览「近 7 天用量图表」的前后端契约回归测试。
//
// 事故（2026-11-22 修复）：图表永远显示「近 7 天暂无用量记录」，而库里明明有数据
// （实测某天 218 请求 / 2875 万 token / 消费 ¥1.95）。
//
// 根因是**两层字段名全部错配**：
//
//	后端 route=overview 返回  {days: [{date, requests, tokens, cached, prompt, cost}]}
//	前端 user-overview.js 读  ov.trend  →  r.d / r.tok / r.req
//
// 于是 map 恒为空、每天补零，图表自然全零。
// 本项目把「前后端字段契约不一致」列为高频 bug 类型，这里用测试锁死契约：
// 后端输出的字段名只要变了，或前端改了读取键，测试立刻失败。
package httpsrv

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// overviewPayload 以某用户身份调 route=overview，返回解析后的 data
func overviewPayload(t *testing.T, s *Server, uid int) map[string]any {
	t.Helper()
	urow, err := s.App.DB.QueryRow("SELECT id, username FROM users WHERE id = ?", uid)
	if err != nil || urow == nil {
		t.Skipf("用户 %d 不存在", uid)
	}
	_, sid := s.sess.create(uid, strOf(urow, "username"), "user")
	req := httptest.NewRequest(http.MethodGet, "/api/user.php?route=overview", nil)
	req.AddCookie(&http.Cookie{Name: userCookieName, Value: sid})
	rec := httptest.NewRecorder()
	s.handleUserAPI(rec, req)

	if rec.Code != 200 {
		t.Fatalf("HTTP %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		OK   bool           `json:"ok"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	return resp.Data
}

// TestOverviewReturnsDaysWithExpectedFields 契约：顶层必须是 days，且每行字段名固定
//
// 前端读的是 ov.days[i].date / .tokens / .requests / .cost。
// 这几个名字任何一处对不上，图表就会静默变成全零（不报错，最难排查）。
func TestOverviewReturnsDaysWithExpectedFields(t *testing.T) {
	s := testServer(t)

	urow, err := s.App.DB.QueryRow("SELECT id FROM users ORDER BY id LIMIT 1")
	if err != nil || urow == nil {
		t.Skip("库里没有用户")
	}
	uid := intOfAny(urow, "id")

	data := overviewPayload(t, s, uid)

	// ① 顶层键必须是 days（前端曾读 trend，导致全零）
	raw, ok := data["days"]
	if !ok {
		t.Fatalf("响应缺少 days 字段，实际键: %v", keysOf(data))
	}
	days, ok := raw.([]any)
	if !ok {
		t.Fatalf("days 应为数组，实际 %T", raw)
	}
	if len(days) != 7 {
		t.Fatalf("days 应为 7 天（连续补零），实际 %d 条", len(days))
	}

	// ② 每行的字段名必须与前端读取键逐字一致
	wantFields := []string{"date", "requests", "tokens", "cached", "prompt", "cost"}
	for i, d := range days {
		row, ok := d.(map[string]any)
		if !ok {
			t.Fatalf("days[%d] 应为对象，实际 %T", i, d)
		}
		for _, f := range wantFields {
			if _, has := row[f]; !has {
				t.Errorf("days[%d] 缺少字段 %q（前端按这个名字读），实际键: %v", i, f, keysOf(row))
			}
		}
		// date 必须是 YYYY-MM-DD，前端靠它 split('-') 生成标签
		if ds, _ := row["date"].(string); len(ds) != 10 || strings.Count(ds, "-") != 2 {
			t.Errorf("days[%d].date = %q，期望 YYYY-MM-DD", i, ds)
		}
	}

	// ③ 日期必须连续且递增（缺口会让横轴错位）
	for i := 1; i < len(days); i++ {
		prev := days[i-1].(map[string]any)["date"].(string)
		cur := days[i].(map[string]any)["date"].(string)
		if cur <= prev {
			t.Errorf("日期未递增：days[%d]=%s, days[%d]=%s", i-1, prev, i, cur)
		}
	}
}

// TestOverviewMatchesFrontendKeys 静态校验：前端读的键必须存在于后端输出里
//
// 这是防「改了一边忘了另一边」的护栏。读 user-overview.js 源码，
// 抽出它对 overview 响应的字段访问，逐个比对后端实际返回的键。
func TestOverviewMatchesFrontendKeys(t *testing.T) {
	root := siteRoot()
	if root == "" {
		t.Skip("未找到站点根")
	}
	jsPath := filepath.Join(root, "static", "js", "user-overview.js")
	rawJS, err := os.ReadFile(jsPath)
	if err != nil {
		t.Skipf("读不到 %s: %v", jsPath, err)
	}
	js := string(rawJS)

	// 只检查**可执行代码**：注释里出现旧字段名（如记录事故原因的说明）不算问题，
	// 否则「解释为什么改」的注释反而会让护栏误报。
	code := stripJSComments(js)

	// ① 前端不得再引用 ov.trend（后端从不返回该键）
	if strings.Contains(code, "ov.trend") {
		t.Error("user-overview.js 仍在读 ov.trend，但后端 overview 返回的是 days")
	}
	// ② 前端必须读 ov.days
	if !strings.Contains(code, "ov.days") {
		t.Error("user-overview.js 未读 ov.days，图表会拿不到数据")
	}
	// ③ 前端必须按后端字段名取值
	for _, field := range []string{"r.tokens", "r.requests"} {
		if !strings.Contains(code, field) {
			t.Errorf("user-overview.js 未按后端字段名读取 %s（字段错配会导致图表全零）", field)
		}
	}
	// ④ 旧字段名不得残留（r.tok / r.req 是错的）
	for _, stale := range []string{"r.tok ", "r.req "} {
		if strings.Contains(code, stale) {
			t.Errorf("user-overview.js 仍引用旧字段 %q", strings.TrimSpace(stale))
		}
	}
}

// stripJSComments 去掉 JS 的 // 行注释与 /* */ 块注释
//
// 实现刻意简单：本项目前端不用正则字面量里的 // 这种歧义写法，
// 逐行处理足够；宁可漏判也不能误报（误报会让护栏被当成噪音删掉）。
func stripJSComments(src string) string {
	var out strings.Builder
	inBlock := false
	for _, line := range strings.Split(src, "\n") {
		l := line
		if inBlock {
			if i := strings.Index(l, "*/"); i >= 0 {
				l = l[i+2:]
				inBlock = false
			} else {
				out.WriteString("\n")
				continue
			}
		}
		if i := strings.Index(l, "/*"); i >= 0 {
			inBlock = true
			l = l[:i]
		}
		if i := strings.Index(l, "//"); i >= 0 {
			l = l[:i]
		}
		out.WriteString(l)
		out.WriteString("\n")
	}
	return out.String()
}

func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}