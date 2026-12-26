// 阶段 7 T7.16：/healthz 管理端会话详细字段（需要真实 admins 表，连不上跳过）。
//
// 与 healthz_test.go 分开：testAuthServer 走 app.New 的 once（全局只取首次
// 调用的 config），同进程内先跑它会把 DB 固定成 127.0.0.1:1。这里直接连本机 MySQL。
package httpsrv

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"aiapigo/internal/app"
	"aiapigo/internal/config"
	"aiapigo/internal/mydb"
	"aiapigo/internal/redisclient"
)

// TestHealthAdminSessionDetailOK 带有效管理端会话：即使来源是公网也给详细字段。
func TestHealthAdminSessionDetailOK(t *testing.T) {
	// 关键：不能调用 testAuthServer / app.New——它用 once 把全局配置钉在
	// 127.0.0.1:1（DB 指向不可达端口）。这里先用本机 MySQL 建好池再构造 App。
	pool := openLocalTestDBForHealth(t)
	if pool == nil {
		t.Skip("本机 MySQL 不可用，跳过需要 admins 表的管理员会话用例")
	}
	rc := redisclient.Open(redisclient.Config{Host: "127.0.0.1", Port: 1, Timeout: 50 * time.Millisecond, PoolSize: 1})
	cfg := &config.Config{DB: config.DBConfig{Name: "local_health_test"}}
	a := &app.App{DB: pool, Redis: rc, Cfg: cfg}
	s := &Server{App: a, sess: newSessionStore()}
	_, sid := s.sess.create(1, "health-test-admin", "admin")
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	req.RemoteAddr = "8.8.8.8:12345"
	req.AddCookie(&http.Cookie{Name: adminCookieName, Value: sid})
	rec := httptest.NewRecorder()
	s.handleHealth(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if _, ok := out["db_name"]; !ok {
		t.Fatalf("管理员会话应含 db_name：%v body=%s", out, rec.Body.String())
	}
	if _, ok := out["config_stale"]; !ok {
		t.Fatalf("管理员会话应含 config_stale：%v body=%s", out, rec.Body.String())
	}
}

// openLocalTestDBForHealth 连本机 MySQL 的测试池；连不上返回 nil。
func openLocalTestDBForHealth(t *testing.T) *mydb.Pool {
	t.Helper()
	cfg, err := config.Load("../..")
	if err != nil {
		return nil
	}
	pool := mydb.Open(mydb.Config{
		Host: cfg.DB.Host, Port: cfg.DB.Port,
		User: cfg.DB.User, Pass: cfg.DB.Pass, DBName: cfg.DB.Name,
		Timeout: 3 * time.Second, PoolSize: 2,
	})
	if _, err := pool.Query("SELECT 1"); err != nil {
		return nil
	}
	// 确保 admins 表里有 id=1 的启用管理员；没有则跳过（不建表不污染）
	rows, err := pool.Query("SELECT id FROM admins WHERE id = 1 AND enabled = 1")
	if err != nil {
		return nil
	}
	if len(rows) == 0 {
		return nil // 没有 id=1 的启用管理员：跳过（不建表不污染数据）
	}
	return pool
}
