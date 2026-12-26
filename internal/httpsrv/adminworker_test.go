package httpsrv

import (
	"aiapigo/internal/app"
	"aiapigo/internal/mydb"
	"aiapigo/internal/settings"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestAdminSettingKeys(t *testing.T) {
	files, err := filepath.Glob("admin*.go")
	if err != nil || len(files) == 0 {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`\.SettingPut\("([^"]+)"`)
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, match := range re.FindAllStringSubmatch(string(b), -1) {
			if _, ok := settings.Get(match[1]); !ok {
				t.Errorf("%s: missing key %s", f, match[1])
			}
		}
	}
}
func TestAdminWriteAuditDB(t *testing.T) {
	if os.Getenv("MYSQL_DB") != "api_worker_test" {
		t.Skip("run after TestWorkerDB")
	}
	db := mydb.Open(mydb.Config{Host: os.Getenv("MYSQL_HOST"), Port: 3306, User: os.Getenv("MYSQL_USER"), Pass: os.Getenv("MYSQL_PASSWORD"), DBName: "api_worker_test"})
	defer db.Close()
	s := Server{App: &app.App{DB: db}}
	count := 0
	for name, m := range adminHandlers {
		if m.ro && !m.sensitive {
			continue
		}
		m.h = func(_ *Server, w http.ResponseWriter, _ *http.Request, _ string, _ *session) {
			w.Write([]byte(`{"ok":true}`))
		}
		req := httptest.NewRequest("POST", "/api/admin?route="+name, strings.NewReader("{}"))
		rec := httptest.NewRecorder()
		s.auditAdminWrite(rec, req, m, name, &session{UID: 401})
		if rec.Code != 200 {
			t.Fatalf("%s status %d", name, rec.Code)
		}
		if _, err := db.QueryRow("SELECT id FROM admin_audit_logs WHERE route=? AND admin_id=401 AND result=1 LIMIT 1", name); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		count++
	}
	t.Log("audited writes and sensitive reads", count)
	if count == 0 {
		t.Fatal("empty registry")
	}
}
