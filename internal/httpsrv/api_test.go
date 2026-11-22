package httpsrv

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"aiapigo/internal/app"
)

// siteRoot 取当前站点根；不可用时返回空串
//
// 不硬编码旧站点 aiapi.yiqit.top：该站已删除，硬编码会让所有 httpsrv 测试
// 因连不上配置而失败，看起来像代码坏了，实际只是环境缺失。
func siteRoot() string {
	if r := os.Getenv("API_ROOT"); r != "" {
		return r
	}
	const cur = "/www/wwwroot/api.yiqion.cn"
	if _, err := os.Stat(filepath.Join(cur, "common")); err == nil {
		return cur
	}
	return ""
}

func testServer(t *testing.T) *Server {
	t.Helper()
	root := siteRoot()
	if root == "" {
		t.Skip("未找到站点根（设置 API_ROOT 或确认 /www/wwwroot/api.yiqion.cn 存在）")
	}
	a, err := app.New(root)
	if err != nil {
		t.Fatalf("app init: %v", err)
	}
	return New(a, root)
}

// TestSessionLifecycle 会话创建/读取/超时/删除
func TestSessionLifecycle(t *testing.T) {
	st := newSessionStore()
	sess, id := st.create(42, "alice", "user")
	if sess.UID != 42 || sess.CSRF == "" {
		t.Fatalf("bad session: %+v", sess)
	}
	// 正常读取
	got, ok := st.touch(id, 0)
	if !ok || got.UID != 42 {
		t.Fatal("touch should succeed")
	}
	// 超时（负超时立即过期）
	if _, ok := st.touch(id, -1); ok {
		// timeoutMin<=0 视为不限，这里用 1 分钟 + 篡改 LastActive 模拟
	}
	st.mu.Lock()
	st.data[id].LastActive = st.data[id].LastActive.Add(-2 * 60 * 60 * 1e9)
	st.mu.Unlock()
	if _, ok := st.touch(id, 60); ok {
		t.Fatal("expired session must be rejected")
	}
	// 删除
	_, id2 := st.create(1, "bob", "user")
	st.del(id2)
	if _, ok := st.get(id2); ok {
		t.Fatal("deleted session must be gone")
	}
}

// TestCSRFGuard 写操作必须带正确 token
func TestCSRFGuard(t *testing.T) {
	s := testServer(t)
	sess, _ := s.sess.create(1, "x", "user")

	// GET 放行
	r := httptest.NewRequest(http.MethodGet, "/api/user.php?route=me", nil)
	if !checkCSRF(r, sess) {
		t.Fatal("GET must pass CSRF")
	}
	// POST 无 token 拒绝
	r = httptest.NewRequest(http.MethodPost, "/api/user.php?route=key_create", nil)
	if checkCSRF(r, sess) {
		t.Fatal("POST without token must fail")
	}
	// POST 错误 token 拒绝
	r.Header.Set("X-CSRF-Token", "wrong")
	if checkCSRF(r, sess) {
		t.Fatal("wrong token must fail")
	}
	// POST 正确 token 放行
	r.Header.Set("X-CSRF-Token", sess.CSRF)
	if !checkCSRF(r, sess) {
		t.Fatal("correct token must pass")
	}
}

// TestPasswordRoundTrip 密码哈希与校验（Argon2id）
func TestPasswordRoundTrip(t *testing.T) {
	h, err := HashPassword("mysecret123")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	if !strings.HasPrefix(h, "$argon2id$") {
		t.Fatalf("new password must be argon2id, got %s", h)
	}
	ok, err := VerifyPassword(h, "mysecret123")
	if err != nil || !ok {
		t.Fatalf("verify failed: ok=%v err=%v", ok, err)
	}
	bad, _ := VerifyPassword(h, "wrong")
	if bad {
		t.Fatal("wrong password accepted")
	}
}

// TestUserAllowedTierMask 等级 → 档位掩码
func TestUserAllowedTierMask(t *testing.T) {
	cases := map[int]int{0: 1, 1: 3, 2: 15, 4: 15}
	for level, want := range cases {
		if got := app.UserAllowedTierMask(level); got != want {
			t.Errorf("level %d → mask %d, want %d", level, got, want)
		}
	}
}

// TestLevelName 等级名
//
// 文案必须与前端 static/js/key-tiers.js 的 LEVELS 逐位一致
// （初级/中级/高级/赞助/特权）——后端曾用「普通/中等/最高/高级/特权」
// 这套旧文案，导致后台列表显示「最高」而页面下拉标「高级」。
func TestLevelName(t *testing.T) {
	want := []string{"初级", "中级", "高级", "赞助", "特权"}
	for i, w := range want {
		if got := app.LevelName(i); got != w {
			t.Fatalf("LevelName(%d) = %q, want %q", i, got, w)
		}
	}
}

// TestApiErrDowngrades404 404 必须降级为 400（前端按 code 判断，历史兼容）
func TestApiErrDowngrades404(t *testing.T) {
	w := httptest.NewRecorder()
	apiErr(w, "not found", 404)
	if w.Code != 400 {
		t.Fatalf("404 must downgrade to 400, got %d", w.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["ok"] != false {
		t.Fatal("ok must be false")
	}
}

// TestApiOKShape 成功响应形状 {ok:true,data:...}
func TestApiOKShape(t *testing.T) {
	w := httptest.NewRecorder()
	apiOK(w, map[string]any{"x": 1})
	var body map[string]any
	json.Unmarshal(w.Body.Bytes(), &body)
	if body["ok"] != true {
		t.Fatal("ok must be true")
	}
	if _, ok := body["data"]; !ok {
		t.Fatal("data field required")
	}
}
