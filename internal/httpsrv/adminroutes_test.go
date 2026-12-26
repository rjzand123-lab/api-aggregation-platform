package httpsrv

import (
	"aiapigo/internal/app"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestAdminRouteSnapshot(t *testing.T) {
	assertAdminRoutes()
	assertAdminPerms()
	b, err := os.ReadFile("testdata/admin_routes_0f8b62e9.txt")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 302 {
		t.Fatal("incomplete snapshot")
	}
	for _, line := range lines {
		var name string
		var ro, pub int
		if _, err := fmt.Sscan(line, &name, &ro, &pub); err != nil {
			t.Fatal(err)
		}
		e, ok := adminHandlers[name]
		if !ok || e.ro != (ro == 1) || e.pub != (pub == 1) {
			t.Error(name)
		}
	}
	for name, e := range adminHandlers {
		if e.module == "" || (!e.ro && e.audit == "") {
			t.Error(name)
		}
		if !e.pub && !app.AdminPermCodeValid(e.permCode(name)) {
			t.Error(name, e.permCode(name))
		}
	}
}
func TestWorkerAdminSafety(t *testing.T) {
	s := &Server{App: &app.App{}}
	e := adminHandlers["config_set"]
	e.h = func(*Server, http.ResponseWriter, *http.Request, string, *session) {
		t.Fatal("missing audit did not prevent write")
	}
	r := httptest.NewRequest("POST", "/api/admin?route=config_set", strings.NewReader(`{"key":"pay_api_key","value":"secret","admin_id":9}`))
	sess := &session{UID: 1}
	a := auditEntry(r, sess, e, "config_set")
	if a.TargetID != "pay_api_key" || a.AdminID != 1 || strings.Contains(fmt.Sprint(a), "secret") {
		t.Fatal(a)
	}
	rec := httptest.NewRecorder()
	s.auditAdminWrite(rec, r, e, "config_set", sess)
	if rec.Code != 503 {
		t.Fatal(rec.Code)
	}
	for range 30 {
		if !s.allowWorkerWrite(1) {
			t.Fatal("early throttle")
		}
	}
	if s.allowWorkerWrite(1) || !s.allowWorkerWrite(2) {
		t.Fatal("throttle scope")
	}
}
