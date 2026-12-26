// Package plugin implements the signed aiapigo HTTP extension protocol v1.
package plugin

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type Manifest struct {
	API          string       `json:"api_version"`
	Name         string       `json:"name"`
	Version      string       `json:"version"`
	Minimum      string       `json:"min_host_version"`
	Capabilities []Capability `json:"capabilities"`
}
type Capability struct {
	Type    string   `json:"type"`
	Actions []string `json:"actions"`
	Path    string   `json:"endpoint"`
	Timeout int      `json:"timeout_ms"`
	Scopes  []string `json:"scopes_requested"`
}
type Request struct {
	API        string          `json:"api_version"`
	ID         string          `json:"call_id"`
	RequestID  string          `json:"request_id"`
	Capability string          `json:"capability"`
	Action     string          `json:"action"`
	Deadline   int             `json:"deadline_ms"`
	Payload    json.RawMessage `json:"payload"`
}
type Handler func(context.Context, Request) (any, error)

func RandomID() string { var b [16]byte; rand.Read(b[:]); return hex.EncodeToString(b[:]) }
func Sign(secret, ts, nonce, id string, body []byte) string {
	h := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(h, "%s\n%s\n%s\n%x", ts, nonce, id, sha256.Sum256(body))
	return hex.EncodeToString(h.Sum(nil))
}
func Headers(h http.Header, secret, name string, r Request, body []byte) {
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	n := RandomID()
	for k, v := range map[string]string{"Plugin": name, "API-Version": "v1", "Call-ID": r.ID, "Request-ID": r.RequestID, "Timestamp": ts, "Nonce": n, "Signature": Sign(secret, ts, n, r.ID, body)} {
		h.Set("X-Aiapigo-"+k, v)
	}
	h.Set("Content-Type", "application/json")
}

type replay struct {
	sync.Mutex
	seen map[string]int64
}

func (c *replay) take(n string, ts int64) bool {
	c.Lock()
	defer c.Unlock()
	now := time.Now().Unix()
	if _, ok := c.seen[n]; ok {
		return false
	}
	if len(c.seen) >= 4096 {
		for k, t := range c.seen {
			if t < now {
				delete(c.seen, k)
			}
		}
	}
	if len(c.seen) >= 65536 {
		return false
	}
	c.seen[n] = ts + 300
	return true
}
func New(m Manifest, secret string, fn Handler) http.Handler {
	mux := http.NewServeMux()
	cache := replay{seen: map[string]int64{}}
	mux.HandleFunc("GET /.well-known/aiapigo-plugin.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(m)
	})
	mux.HandleFunc("POST /", func(w http.ResponseWriter, r *http.Request) {
		body, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 256<<10))
		head := func(k string) string { return r.Header.Get("X-Aiapigo-" + k) }
		ts, n, id := head("Timestamp"), head("Nonce"), head("Call-ID")
		stamp, err := strconv.ParseInt(ts, 10, 64)
		now := time.Now().Unix()
		if e != nil || err != nil || stamp < now-300 || stamp > now+300 || len(secret) < 32 || head("Plugin") != m.Name || head("API-Version") != "v1" || len(n) != 32 || len(id) != 32 || !hmac.Equal([]byte(head("Signature")), []byte(Sign(secret, ts, n, id, body))) || !cache.take(n, stamp) {
			w.WriteHeader(401)
			return
		}
		var call Request
		if json.Unmarshal(body, &call) != nil || call.ID != id || call.API != "v1" || call.RequestID != head("Request-ID") || call.Deadline < 1 {
			w.WriteHeader(400)
			return
		}
		allowed := false
		for _, c := range m.Capabilities {
			for _, op := range c.Actions {
				if c.Type == call.Capability && op == call.Action && r.URL.Path == c.Path && call.Deadline <= c.Timeout {
					allowed = true
				}
			}
		}
		if !allowed {
			w.WriteHeader(403)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), time.Duration(call.Deadline)*time.Millisecond)
		defer cancel()
		defer func() {
			if recover() != nil {
				w.WriteHeader(500)
			}
		}()
		result, err := fn(ctx, call)
		response := map[string]any{"ok": true, "result": result}
		if err != nil {
			response = map[string]any{"ok": false, "error": map[string]any{"code": "handler", "retryable": true}}
		}
		raw, err := json.Marshal(response)
		if err != nil || len(raw) > 256<<10 {
			w.WriteHeader(500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Aiapigo-Signature", Sign(secret, "response", n, id, raw))
		w.Write(raw)
	})
	return mux
}

// Serve listens on loopback by default. Terminate TLS at a trusted proxy.
func Serve(m Manifest, fn Handler) error {
	secret := os.Getenv("PLUGIN_SECRET")
	if len(secret) < 32 {
		return fmt.Errorf("PLUGIN_SECRET too short")
	}
	addr := strings.TrimSpace(os.Getenv("PLUGIN_ADDR"))
	if addr == "" {
		addr = "127.0.0.1:24560"
	}
	srv := &http.Server{Addr: addr, Handler: New(m, secret, fn), ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 35 * time.Second, IdleTimeout: 30 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- srv.ListenAndServe() }()
	select {
	case e := <-done:
		return e
	case <-ctx.Done():
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(c)
	}
}
