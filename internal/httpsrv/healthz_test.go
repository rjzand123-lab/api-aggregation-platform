// 阶段 7 T7.16：/healthz 健康检查信息收敛测试。
//
// 匿名请求只看到 {ok, db, redis}；db_name 与 config_stale 只给
// 「有效管理端会话」或内网白名单来源（127.0.0.1 / 10.x 等）。
// 状态码语义不变：DB/Redis 任一不可用 → 503，否则 200。
package httpsrv

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// healthTestServer 构造一个不依赖 DB/Redis 的 Server：testAuthServer 的
// 配置指向 127.0.0.1:1（必然连不上），所以 healthy 恒 false → 503。
func healthTestServer(t *testing.T) *Server {
	t.Helper()
	s := testAuthServer(t)
	if s.sess == nil {
		s.sess = newSessionStore()
	}
	return s
}

// healthCall 直接调用 handleHealth 并解出 JSON 对象。
func healthCall(t *testing.T, s *Server, req *http.Request) (int, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	s.handleHealth(rec, req)
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("健康检查响应不是合法 JSON：%v, body=%s", err, rec.Body.String())
	}
	return rec.Code, out
}

// TestHealthAnonymousHidesDetail 匿名请求（公网来源）只回 {ok,db,redis}。
func TestHealthAnonymousHidesDetail(t *testing.T) {
	s := healthTestServer(t)
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	req.RemoteAddr = "8.8.8.8:12345" // 公网地址，非内网白名单
	code, out := healthCall(t, s, req)

	// 状态码语义：healthy 才 200，否则 503（不依赖本机 DB 实际是否可达）
	want := http.StatusServiceUnavailable
	if ok, _ := out["ok"].(bool); ok {
		want = http.StatusOK
	}
	if code != want {
		t.Fatalf("状态码应与 ok 一致：code=%d ok=%v", code, out["ok"])
	}
	if _, ok := out["db_name"]; ok {
		t.Fatalf("匿名响应不应含 db_name：%v", out)
	}
	if _, ok := out["config_stale"]; ok {
		t.Fatalf("匿名响应不应含 config_stale：%v", out)
	}
	if _, ok := out["ok"]; !ok {
		t.Fatalf("匿名响应应含 ok：%v", out)
	}
	if _, ok := out["db"]; !ok {
		t.Fatalf("匿名响应应含 db：%v", out)
	}
	if _, ok := out["redis"]; !ok {
		t.Fatalf("匿名响应应含 redis：%v", out)
	}
}

// TestHealthLoopbackGetsDetail 内网/回环来源（内网白名单）给详细字段。
func TestHealthLoopbackGetsDetail(t *testing.T) {
	s := healthTestServer(t)
	for _, addr := range []string{"127.0.0.1:12345", "10.0.0.5:1234", "192.168.1.9:80", "[::1]:1234"} {
		req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
		req.RemoteAddr = addr
		_, out := healthCall(t, s, req)
		if _, ok := out["db_name"]; !ok {
			t.Fatalf("%s: 内网来源应含 db_name：%v", addr, out)
		}
		if _, ok := out["config_stale"]; !ok {
			t.Fatalf("%s: 内网来源应含 config_stale：%v", addr, out)
		}
	}
}

// TestHealthXFFDoesNotGrantDetail 伪造 X-Forwarded-For 为内网 IP 不能拿到详细字段。
func TestHealthXFFDoesNotGrantDetail(t *testing.T) {
	s := healthTestServer(t)
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	req.RemoteAddr = "8.8.8.8:12345"
	req.Header.Set("X-Forwarded-For", "127.0.0.1")
	_, out := healthCall(t, s, req)
	if _, ok := out["db_name"]; ok {
		t.Fatalf("伪造 XFF 不应拿到 db_name：%v", out)
	}
	if _, ok := out["config_stale"]; ok {
		t.Fatalf("伪造 XFF 不应拿到 config_stale：%v", out)
	}
}

// TestHealthDetailAllowed healthDetailAllowed 边界：回环/私有 IP 放行，公网/非法 IP 拒绝。
func TestHealthDetailAllowed(t *testing.T) {
	s := healthTestServer(t)
	cases := []struct {
		addr string
		want bool
	}{
		{"127.0.0.1:1", true},
		{"10.1.2.3:1", true},
		{"192.168.1.1:1", true},
		{"172.16.0.1:1", true},
		{"8.8.8.8:1", false},
		{"1.1.1.1:1", false},
		{"not-an-ip:1", false},
	}
	for _, c := range cases {
		req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
		req.RemoteAddr = c.addr
		if got := s.healthDetailAllowed(req); got != c.want {
			t.Fatalf("healthDetailAllowed(%q) = %v, 期望 %v", c.addr, got, c.want)
		}
	}
}
