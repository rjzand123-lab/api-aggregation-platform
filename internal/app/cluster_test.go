package app

import (
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestClusterAdmission(t *testing.T) {
	if os.Getenv("HA_TEST") != "1" {
		t.Skip("isolated Redis only")
	}
	p, close := testRedis(t)
	defer close()
	nodes := []*App{newTestApp(p), newTestApp(p)}
	var wg sync.WaitGroup
	var ok atomic.Int64
	for n := range 48 {
		wg.Go(func() {
			if nodes[n%2].admitRPM("test", "key", "ip", 10) {
				ok.Add(1)
			}
		})
	}
	wg.Wait()
	if ok.Load() != 10 {
		t.Fatal(ok.Load())
	}
	if nodes[0].admitRPM("test", "other", "ip", 10) {
		t.Fatal("shared IP")
	}
	if !nodes[1].admitRPM("test", "other", "free", 1) {
		t.Fatal("rejected requests counted")
	}
}

func TestContentDDL(t *testing.T) {
	if !strings.HasSuffix(schemaMigrationContentTables[0], "'") {
		t.Fatal("unexpected trailing characters after comment")
	}
}
