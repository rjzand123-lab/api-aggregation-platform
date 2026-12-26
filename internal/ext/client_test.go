package ext

import (
	sdk "aiapigo/sdk/go"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func example() sdk.Manifest {
	return sdk.Manifest{API: "v1", Name: "test-notifier", Version: "1.1.0", Minimum: "1.0.0", Capabilities: []sdk.Capability{{Type: "notifier", Actions: []string{"send"}, Path: "/send", Timeout: 500, Scopes: []string{"alert.send"}}}}
}
func TestContract(t *testing.T) {
	for _, url := range []string{"http://example.org", "https://127.0.0.1", "https://169.254.169.254", "https://[::1]", "https://localhost", "https://user@example.org", "https://10.0.0.1", "https://example.org/path"} {
		if Origin(url) == nil {
			t.Fatal(url)
		}
	}
	for _, v := range []string{"1.0", "01.1.0", "2.0.0", "1.0.1", ""} {
		m := example()
		m.Minimum = v
		if Validate(m) == nil {
			t.Error(v)
		}
	}
	if Approved(example(), []string{"export.read"}) || Validate(example()) != nil {
		t.Fatal("approval")
	}
	for _, raw := range []string{strings.Repeat("[", 17) + strings.Repeat("]", 17), strings.Repeat(" ", 262145) + "{}"} {
		if _, e := readJSON(strings.NewReader(raw)); e == nil {
			t.Fatal("bounds")
		}
	}
	var r Registry[string]
	r.Register("test", []string{"Alias"}, "value")
	if v, ok := r.Lookup("alias"); !ok || v != "value" {
		t.Fatal("alias")
	}
	defer func() {
		if recover() == nil {
			t.Fatal("duplicate")
		}
	}()
	r.Register("ALIAS", nil, "bad")
}
func TestSignedRoundTrip(t *testing.T) {
	key := strings.Repeat("A", 40)
	for _, cap := range []sdk.Capability{example().Capabilities[0], {Type: "exporter", Actions: []string{"export"}, Path: "/export", Timeout: 1000, Scopes: []string{"export.read"}}} {
		m := example()
		m.Capabilities[0] = cap
		m.Name = "test-" + cap.Type
		srv := httptest.NewTLSServer(sdk.New(m, key, func(ctx context.Context, c sdk.Request) (any, error) { return map[string]int{"count": 1}, nil }))
		defer srv.Close()
		// Use only the test TLS endpoint, retaining the production origin validation.
		old := client
		defer func() { client = old }()
		client = &http.Client{Transport: roundFunc(func(req *http.Request) (*http.Response, error) {
			req.URL.Host = srv.Listener.Addr().String()
			return srv.Client().Transport.RoundTrip(req)
		})}
		p := Remote{Manifest: m, Endpoint: "https://plugin.example", Grants: cap.Scopes, Secret: key}
		got, e := p.Invoke(t.Context(), sdk.Request{Capability: cap.Type, Action: cap.Actions[0], Payload: json.RawMessage("{}")})
		if e != nil || string(got) != `{"count":1}` {
			t.Fatal(string(got), e)
		}
		p.Grants = nil
		if _, e = p.Invoke(t.Context(), sdk.Request{Capability: cap.Type, Action: cap.Actions[0]}); e != ErrPolicy {
			t.Fatal(e)
		}
		client = old
	}
}

type roundFunc func(*http.Request) (*http.Response, error)

func (f roundFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestIsolation(t *testing.T) {
	c := example().Capabilities[0]
	c.Timeout = 5
	_, e := isolate(t.Context(), "timeout", c, func(ctx context.Context) (json.RawMessage, error) { <-ctx.Done(); return nil, ctx.Err() })
	if !errors.Is(e, context.DeadlineExceeded) {
		t.Fatal(e)
	}
	name := sdk.RandomID()
	f := func(ctx context.Context) (json.RawMessage, error) { panic("sensitive") }
	for range 5 {
		if _, e := isolate(t.Context(), name, c, f); e != ErrRemote {
			t.Fatal(e)
		}
	}
	if _, e := isolate(t.Context(), name, c, f); e != ErrBusy {
		t.Fatal(e)
	}
	v, _ := gates.Load(name)
	v.(*circuit).until = time.Now().Add(-time.Second)
	if _, e := isolate(t.Context(), name, c, func(ctx context.Context) (json.RawMessage, error) { return nil, nil }); e != nil {
		t.Fatal(e)
	}
}
