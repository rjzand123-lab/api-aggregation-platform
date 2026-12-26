// Smoke-test a locally started SDK example over loopback. Never accepts arbitrary URLs.
package main

import (
	sdk "aiapigo/sdk/go"
	"bytes"
	"crypto/hmac"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"
)

func main() {
	const base = "http://127.0.0.1:24560"
	c := http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, e := c.Get(base + "/.well-known/aiapigo-plugin.json")
	if e != nil {
		panic(e)
	}
	var m sdk.Manifest
	if err := json.NewDecoder(io.LimitReader(resp.Body, 65536)).Decode(&m); err != nil {
		panic(err)
	}
	resp.Body.Close()
	cap := m.Capabilities[0]
	key := os.Getenv("PLUGIN_SECRET")
	call := sdk.Request{API: "v1", ID: sdk.RandomID(), RequestID: "sdk-example", Capability: cap.Type, Action: cap.Actions[0], Deadline: 1000, Payload: json.RawMessage(`{"id":1,"severity":1,"rows":[{"id":42,"status":"ok"}]}`)}
	raw, _ := json.Marshal(call)
	req, e := http.NewRequest("POST", base+cap.Path, bytes.NewReader(raw))
	if e != nil {
		panic(e)
	}
	sdk.Headers(req.Header, key, m.Name, call, raw)
	resp, e = c.Do(req)
	if e != nil {
		panic(e)
	}
	defer resp.Body.Close()
	b, e := io.ReadAll(io.LimitReader(resp.Body, 262145))
	var v struct{ OK bool }
	sig := sdk.Sign(key, "response", req.Header.Get("X-Aiapigo-Nonce"), call.ID, b)
	if e != nil || resp.StatusCode != 200 || !hmac.Equal([]byte(sig), []byte(resp.Header.Get("X-Aiapigo-Signature"))) || json.Unmarshal(b, &v) != nil || !v.OK {
		panic("invalid response")
	}
	fmt.Println(m.Name, "signed call passed")
}
