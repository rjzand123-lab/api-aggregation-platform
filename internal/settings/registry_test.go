package settings

import "testing"

func TestValidation(t *testing.T) {
	for _, s := range All() {
		if _, err := Validate(s, s.Default); err != nil {
			t.Fatal(s.Key)
		}
	}
	for k, v := range map[string]string{"worker_max_parallel": "1", "worker_drain_timeout": "121", "structured_log_level": "trace", "raw_request_store": "maybe", "cb_fail_rate": "NaN", "log_archive_dir": "../other", "log_retention_days": `{"request_logs":0}`} {
		s, ok := Get(k)
		if !ok {
			t.Fatal(k)
		}
		if _, err := Validate(s, v); err == nil {
			t.Error(k)
		}
	}
	if _, ok := Get("unknown"); ok {
		t.Fatal("unknown key")
	}
	s, _ := Get("billing_v2")
	if v, e := Validate(s, "true"); v != "1" || e != nil {
		t.Fatal(v, e)
	}
	defer func() {
		if recover() == nil {
			t.Fatal("duplicate accepted")
		}
	}()
	Register(s)
}
