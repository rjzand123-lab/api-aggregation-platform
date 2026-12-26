package app

import (
	"aiapigo/internal/config"
	"aiapigo/internal/mydb"
	"aiapigo/internal/redisclient"
	"crypto/rand"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Shared fixtures referenced by the existing account, moderation and delivery suites.
// Never borrow the site's actual credentials for a mutating integration test.
func newTestApp(pool *redisclient.Pool) *App {
	return &App{Cfg: &config.Config{}, loc: time.Local, Redis: pool, l1: newTTLCache()}
}
func newCtxTestApp(values map[string]string) *App {
	a := newTestApp(nil)
	for k, v := range values {
		a.L1Set("setting:"+k, v, time.Hour)
	}
	return a
}
func newModerationApp(t *testing.T) *App {
	a := newTestApp(nil)
	a.Cfg.RuntimeDir = t.TempDir()
	return a
}
func testRedis(t *testing.T) (*redisclient.Pool, func()) {
	t.Helper()
	port, _ := strconv.Atoi(os.Getenv("REDIS_PORT"))
	if port == 0 {
		port = 6379
	}
	pool := redisclient.Open(redisclient.Config{Host: "127.0.0.1", Port: port, Prefix: "test_session_route:" + rand.Text() + ":", Timeout: time.Second})
	if _, err := pool.Do("PING"); err != nil {
		pool.Close()
		t.Skipf("Redis 未就绪: %v", err)
	}
	return pool, pool.Close
}
func newDeliverTestApp(t *testing.T) *App {
	t.Helper()
	name := os.Getenv("MYSQL_DB")
	if !strings.HasSuffix(name, "_test") {
		t.Skip("需要独立 MYSQL_DB=*_test")
	}
	port, _ := strconv.Atoi(os.Getenv("MYSQL_PORT"))
	if port == 0 {
		port = 3306
	}
	a := newTestApp(nil)
	a.DB = mydb.Open(mydb.Config{Host: os.Getenv("MYSQL_HOST"), Port: port, User: os.Getenv("MYSQL_USER"), Pass: os.Getenv("MYSQL_PASSWORD"), DBName: name})
	t.Cleanup(a.DB.Close)
	return a
}
func newDeliverTestUser(t *testing.T, a *App, level int) int {
	_, id, e := a.DB.Exec("INSERT INTO users(username,pass_hash,level,enabled) VALUES(?,?,?,1)", "t_"+rand.Text(), "x", level)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		a.DB.Exec("DELETE FROM user_extra_grant_batches WHERE user_id=?", id)
		a.DB.Exec("DELETE FROM users WHERE id=?", id)
	})
	return int(id)
}
func newDeliverTestProduct(t *testing.T, a *App, kind string, mask int, limit int64, days int) int {
	_, id, e := a.DB.Exec("INSERT INTO products(name,kind,price_fen,tier_mask,token_limit,expire_days,stock,enabled) VALUES(?,?,3000,?,?,?,10,1)", rand.Text(), kind, mask, limit, days)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { a.DB.Exec("DELETE FROM products WHERE id=?", id) })
	return int(id)
}
func newCreatedOrder(t *testing.T, a *App, uid, pid, amount int) *PayOrder {
	o, e := a.newPayOrderRow(uid, amount, "测试商品", Itoa(pid))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { a.DB.Exec("DELETE FROM pay_orders WHERE out_trade_no=?", o.OutTradeNo) })
	return o
}
func userGrantRows(t *testing.T, a *App, uid int) []map[string]any {
	rows, e := a.DB.Query("SELECT * FROM user_extra_grant_batches WHERE user_id=?", uid)
	if e != nil {
		t.Fatal(e)
	}
	return rows
}
func userBalanceOf(t *testing.T, a *App, uid int) float64 {
	b, _ := pocketsOf(t, a, uid)
	return b
}
func deliverStateOf(t *testing.T, a *App, no string) string {
	row, e := a.DB.QueryRow("SELECT state FROM pay_deliver_records WHERE out_trade_no=?", no)
	if e != nil {
		t.Fatal(e)
	}
	return strOf(row, "state")
}
