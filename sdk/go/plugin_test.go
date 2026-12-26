package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestAuth(t *testing.T) {
	m := Manifest{API: "v1", Name: "example", Capabilities: []Capability{{Type: "notifier", Actions: []string{"send"}, Path: "/send", Timeout: 3000}}}
	key := strings.Repeat("x", 40)
	n := 0
	h := New(m, key, func(_ context.Context, r Request) (any, error) { n++; return "ok", nil })
	c := Request{API: "v1", Capability: "notifier", Action: "send", Deadline: 500, ID: RandomID()}
	b, _ := json.Marshal(c)
	hdr := http.Header{}
	Headers(hdr, key, m.Name, c, b)
	run := func(body []byte, want int) {
		r := httptest.NewRequest("POST", "/send", bytes.NewReader(body))
		r.Header = hdr.Clone()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%d != %d", w.Code, want)
		}
	}
	run([]byte("{}"), 401)
	run(b, 200)
	run(b, 401)
	ts := strconv.FormatInt(time.Now().Unix()-301, 10)
	nonce := RandomID()
	hdr.Set("X-Aiapigo-Timestamp", ts)
	hdr.Set("X-Aiapigo-Nonce", nonce)
	hdr.Set("X-Aiapigo-Signature", Sign(key, ts, nonce, c.ID, b))
	run(b, 401)
	if n != 1 {
		t.Fatal(n)
	}
}
