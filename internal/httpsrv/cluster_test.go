package httpsrv

import (
	"aiapigo/internal/app"
	"aiapigo/internal/redisclient"
	"net/http/httptest"
	"os"
	"testing"
)

func TestProbes(t *testing.T) {
	s := &Server{}
	s.SetDraining()
	r := httptest.NewRequest("GET", "/healthz", nil)
	rec := httptest.NewRecorder()
	s.handleHealth(rec, r)
	if rec.Code != 200 {
		t.Fatal(rec.Code)
	}
	rec = httptest.NewRecorder()
	s.handleReady(rec, r)
	if rec.Code != 503 {
		t.Fatal(rec.Code)
	}
}
func TestClusterRedis(t *testing.T) {
	if os.Getenv("HA_TEST") != "1" {
		t.Skip("isolated Redis only")
	}
	prefix := randomHex(12) + ":"
	node := func() *Server {
		pool := redisclient.Open(redisclient.Config{Host: "127.0.0.1", Port: 6379, Prefix: prefix})
		t.Cleanup(pool.Close)
		s := &Server{App: &app.App{Redis: pool, Cluster: true}, sess: &sessionStore{}}
		s.UseRedisSessions()
		return s
	}
	a, b := node(), node()
	x, id := a.sess.create(9, "admin", "admin")
	if id == "" {
		t.Fatal("login")
	}
	if y, ok := b.sess.touch(id, 5); !ok || y.CSRF != x.CSRF {
		t.Fatal("csrf")
	}
	_, next := b.sess.create(9, "admin", "admin")
	if _, ok := a.sess.get(id); ok {
		t.Fatal("stale login")
	}
	if a.sess.delByUID(9, "admin", next) != 0 || b.sess.delByUID(9, "admin", "") != 1 {
		t.Fatal("revoke")
	}
	if _, ok := a.sess.get(next); ok {
		t.Fatal("revoked")
	}
	if !a.App.KeyLeaseAcquireToken(2, "a") {
		t.Fatal("claim")
	}
	b.App.KeyLeaseReleaseToken(2, "b")
	if b.App.KeyLeaseRenewToken(2, "b") || !a.App.KeyLeaseRenewToken(2, "a") {
		t.Fatal("lease")
	}
	for range 15 {
		if !a.allowWorkerWrite(1) || !b.allowWorkerWrite(1) {
			t.Fatal("early limit")
		}
	}
	if b.allowWorkerWrite(1) {
		t.Fatal("limit")
	}
}
