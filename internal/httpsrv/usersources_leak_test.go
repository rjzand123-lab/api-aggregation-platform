// 用户端「我的 API 源」越权泄露的接口层回归测试。
//
// 事故：userSourcesList 用 SourcesForUser(&uid) 返回「本人源 + 全部全局源」，
// 普通用户打开该页面就看到了管理员后台的整套渠道清单（含上游 base_url、
// 真实模型名、model_map、model_aliases）。
//
// 同时锁死第二个缺陷：前端过滤器写的是 `!s.is_relay`，但后端从不返回该字段，
// undefined 恒为假值 → 过滤等于没生效。这里直接断言该字段真实存在。
package httpsrv

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestUserSourcesListHidesGlobalSources 接口响应里不得出现 user_id IS NULL 的全局源
func TestUserSourcesListHidesGlobalSources(t *testing.T) {
	s := testServer(t)

	// 找一个真实用户 + 确认库里确实有全局源（否则测不出泄露）
	urow, err := s.App.DB.QueryRow("SELECT id FROM users ORDER BY id LIMIT 1")
	if err != nil || urow == nil {
		t.Skip("库里没有用户")
	}
	uid := intOfAny(urow, "id")

	grow, err := s.App.DB.QueryRow(
		"SELECT id, name FROM api_sources WHERE user_id IS NULL LIMIT 1")
	if err != nil || grow == nil {
		t.Skip("库里没有全局源，无法验证排除逻辑")
	}
	globalID := intOfAny(grow, "id")
	globalName := strOf(grow, "name")

	user, err := s.App.UserByID(uid)
	if err != nil || user == nil {
		t.Skip("用户记录读不到")
	}

	req := httptest.NewRequest(http.MethodGet, "/api/user.php?route=sources", nil)
	rec := httptest.NewRecorder()
	s.userSourcesList(rec, req, "sources", nil, user)

	if rec.Code != 200 {
		t.Fatalf("状态码 = %d，body = %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		OK   bool `json:"ok"`
		Data struct {
			Sources []map[string]any `json:"sources"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("解析响应失败: %v，body = %s", err, rec.Body.String())
	}

	for _, src := range resp.Data.Sources {
		if intOfAny(src, "id") == globalID {
			t.Fatalf("响应里出现了全局源 #%d(%s)——这正是管理端配置泄露",
				globalID, globalName)
		}
		if isOwn, _ := src["is_own"].(bool); !isOwn {
			t.Fatalf("响应里出现了非自有源 #%d：用户端不该看到别人的源",
				intOfAny(src, "id"))
		}
	}
}

// TestUserSourcesListReturnsIsRelay 前端过滤器依赖 is_relay 字段，必须真实返回
//
// 字段缺失时 `!s.is_relay` 恒为 true，前端过滤形同虚设，反代源照样列出。
func TestUserSourcesListReturnsIsRelay(t *testing.T) {
	s := testServer(t)

	urow, err := s.App.DB.QueryRow(
		"SELECT user_id FROM api_sources WHERE user_id IS NOT NULL LIMIT 1")
	if err != nil || urow == nil {
		t.Skip("库里没有用户自有源，无法验证字段")
	}
	uid := intOfAny(urow, "user_id")

	user, err := s.App.UserByID(uid)
	if err != nil || user == nil {
		t.Skip("用户记录读不到")
	}

	req := httptest.NewRequest(http.MethodGet, "/api/user.php?route=sources", nil)
	rec := httptest.NewRecorder()
	s.userSourcesList(rec, req, "sources", nil, user)

	var resp struct {
		Data struct {
			Sources []map[string]any `json:"sources"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	if len(resp.Data.Sources) == 0 {
		t.Skip("该用户没有自有源")
	}
	for _, src := range resp.Data.Sources {
		if _, ok := src["is_relay"]; !ok {
			t.Fatalf("源 #%d 的响应缺少 is_relay 字段：前端过滤会静默失效",
				intOfAny(src, "id"))
		}
	}
}
