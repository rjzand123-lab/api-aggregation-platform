package redisclient

import (
	"testing"
	"time"
)

func testPool(t *testing.T) *Pool {
	t.Helper()
	p := Open(Config{Host: "127.0.0.1", Port: 6379, Prefix: "gotest:", Timeout: 3 * time.Second, PoolSize: 4})
	t.Cleanup(func() {
		_, _ = p.Del("k1", "k2", "counter")
		p.Close()
	})
	return p
}

func TestPing(t *testing.T) {
	p := testPool(t)
	if err := p.Ping(); err != nil {
		t.Fatalf("ping failed: %v", err)
	}
}

func TestSetGet(t *testing.T) {
	p := testPool(t)
	if err := p.Set("k1", "hello 中文"); err != nil {
		t.Fatalf("set: %v", err)
	}
	v, err := p.Get("k1")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if v != "hello 中文" {
		t.Fatalf("mismatch: %q", v)
	}
}

func TestGetMissing(t *testing.T) {
	p := testPool(t)
	_, err := p.Get("definitely-not-exists-xyz")
	if err == nil {
		t.Fatal("expected ErrNil")
	}
}

func TestSetEXAndTTL(t *testing.T) {
	p := testPool(t)
	if err := p.SetEX("k2", 60, "v"); err != nil {
		t.Fatalf("setex: %v", err)
	}
	ttl, err := p.TTL("k2")
	if err != nil {
		t.Fatalf("ttl: %v", err)
	}
	if ttl <= 0 || ttl > 60 {
		t.Fatalf("unexpected ttl: %d", ttl)
	}
}

func TestIncr(t *testing.T) {
	p := testPool(t)
	_, _ = p.Del("counter")
	for i := 1; i <= 3; i++ {
		n, err := p.Incr("counter")
		if err != nil {
			t.Fatalf("incr: %v", err)
		}
		if n != int64(i) {
			t.Fatalf("want %d got %d", i, n)
		}
	}
}

func TestScan(t *testing.T) {
	p := testPool(t)
	_, _ = p.Del("scan:a", "scan:b")
	_ = p.Set("scan:a", "1")
	_ = p.Set("scan:b", "2")
	keys, err := p.ScanAll("scan:*")
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if len(keys) != 2 {
		t.Fatalf("want 2 keys, got %v", keys)
	}
}

// TestPrefixIsolation 验证前缀生效：进程内前缀不同则键空间独立
// （对应知识库记录的事故：主备站共用前缀导致 sources_enabled 串站）
func TestPrefixIsolation(t *testing.T) {
	a := Open(Config{Host: "127.0.0.1", Port: 6379, Prefix: "isoA:", Timeout: 2 * time.Second})
	b := Open(Config{Host: "127.0.0.1", Port: 6379, Prefix: "isoB:", Timeout: 2 * time.Second})
	defer a.Close()
	defer b.Close()
	_ = a.Set("shared", "fromA")
	if _, err := b.Get("shared"); err == nil {
		t.Fatal("prefix isolation broken: b can read a's key")
	}
	_, _ = a.Del("shared")
}

func TestConcurrent(t *testing.T) {
	p := testPool(t)
	done := make(chan error, 10)
	for i := 0; i < 10; i++ {
		go func() {
			_, err := p.Get("nope")
			if err != nil && err.Error() != "redis: nil" {
				done <- err
				return
			}
			done <- nil
		}()
	}
	for i := 0; i < 10; i++ {
		if err := <-done; err != nil {
			t.Fatalf("concurrent: %v", err)
		}
	}
}
