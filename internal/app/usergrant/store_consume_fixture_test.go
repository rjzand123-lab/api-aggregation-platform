package usergrant

import (
	"aiapigo/internal/mydb"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func newConsumeTestStore(t *testing.T) *Store {
	t.Helper()
	name := os.Getenv("MYSQL_DB")
	if !strings.HasSuffix(name, "_test") {
		t.Skip("需要独立的 MYSQL_DB=*_test")
	}
	port, _ := strconv.Atoi(os.Getenv("MYSQL_PORT"))
	if port == 0 {
		port = 3306
	}
	db := mydb.Open(mydb.Config{Host: os.Getenv("MYSQL_HOST"), Port: port, User: os.Getenv("MYSQL_USER"), Pass: os.Getenv("MYSQL_PASSWORD"), DBName: name})
	t.Cleanup(db.Close)
	return &Store{DB: db, Now: time.Now}
}
func newConsumeTestBatch(t *testing.T, s *Store, limit int64, mask int) (int, int) {
	t.Helper()
	uid := newPartsTestBatch(t, s, limit, PartUsage{}, mask)
	row, err := s.DB.QueryRow("SELECT id FROM user_extra_grant_batches WHERE user_id=?", uid)
	if err != nil {
		t.Fatal(err)
	}
	return uid, grantFromRow(row).ID
}
