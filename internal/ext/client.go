package ext

import (
	sdk "aiapigo/sdk/go"
	"bytes"
	"context"
	"crypto/hmac"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func allowed(ip net.IP) bool {
	return ip.IsGlobalUnicast() && !ip.IsPrivate() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() && !ip.IsUnspecified()
}
func Origin(endpoint string) error {
	u, e := url.Parse(endpoint)
	if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.ContainsAny(endpoint, "#%") || strings.EqualFold(strings.TrimSuffix(u.Hostname(), "."), "localhost") || len(endpoint) > 240 {
		return ErrPolicy
	}
	if ip := net.ParseIP(u.Hostname()); ip != nil && !allowed(ip) {
		return ErrPolicy
	}
	return nil
}
func dial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, e := net.SplitHostPort(addr)
	if e != nil {
		return nil, ErrPolicy
	}
	ips, e := net.DefaultResolver.LookupIPAddr(ctx, host)
	if e != nil || len(ips) == 0 {
		return nil, ErrRemote
	}
	for _, ip := range ips {
		if !allowed(ip.IP) || ip.Zone != "" {
			return nil, ErrPolicy
		}
	}
	d := net.Dialer{Timeout: 2 * time.Second}
	return d.DialContext(ctx, network, net.JoinHostPort(ips[0].IP.String(), port))
}

var client = &http.Client{Transport: &http.Transport{DialContext: dial, DisableCompression: true, TLSHandshakeTimeout: 3 * time.Second, ResponseHeaderTimeout: 5 * time.Second, MaxResponseHeaderBytes: 16 << 10, MaxIdleConns: 32, IdleConnTimeout: 30 * time.Second}, CheckRedirect: func(*http.Request, []*http.Request) error { return ErrPolicy }}

func readJSON(body io.Reader) ([]byte, error) {
	b, e := io.ReadAll(io.LimitReader(body, 262145))
	if e != nil || len(b) > 262144 || !json.Valid(b) {
		return nil, ErrRemote
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	depth := 0
	for {
		tok, e := dec.Token()
		if e == io.EOF {
			break
		}
		if e != nil {
			return nil, ErrRemote
		}
		if d, ok := tok.(json.Delim); ok {
			if d == '{' || d == '[' {
				depth++
			} else {
				depth--
			}
			if depth > 16 {
				return nil, ErrRemote
			}
		}
	}
	return b, nil
}
func Fetch(ctx context.Context, origin string) (sdk.Manifest, error) {
	var m sdk.Manifest
	if Origin(origin) != nil {
		return m, ErrPolicy
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", origin+"/.well-known/aiapigo-plugin.json", nil)
	if err != nil {
		return m, ErrPolicy
	}
	resp, err := client.Do(req)
	if err != nil {
		return m, ErrRemote
	}
	defer resp.Body.Close()
	b, e := readJSON(resp.Body)
	if e != nil || resp.StatusCode != 200 || json.Unmarshal(b, &m) != nil {
		return sdk.Manifest{}, ErrRemote
	}
	return m, Validate(m)
}

type Remote struct {
	Manifest         sdk.Manifest
	Grants           []string
	Endpoint, Secret string
}

func (p Remote) Invoke(ctx context.Context, c sdk.Request) (json.RawMessage, error) {
	cap, err := Resolve(p.Manifest, p.Grants, c.Capability, c.Action)
	if err != nil || len(p.Secret) < 32 || Origin(p.Endpoint) != nil {
		return nil, ErrPolicy
	}
	c.API = "v1"
	c.Deadline = cap.Timeout
	if c.ID == "" {
		c.ID = sdk.RandomID()
	}
	raw, err := json.Marshal(c)
	if err != nil || len(raw) > 262144 {
		return nil, ErrPolicy
	}
	return isolate(ctx, p.Manifest.Name, cap, func(ctx context.Context) (json.RawMessage, error) {
		req, err := http.NewRequestWithContext(ctx, "POST", p.Endpoint+cap.Path, bytes.NewReader(raw))
		if err != nil {
			return nil, ErrPolicy
		}
		sdk.Headers(req.Header, p.Secret, p.Manifest.Name, c, raw)
		resp, e := client.Do(req)
		if e != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, ErrRemote
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return nil, ErrRemote
		}
		b, e := readJSON(resp.Body)
		if e != nil {
			return nil, e
		}
		sig := sdk.Sign(p.Secret, "response", req.Header.Get("X-Aiapigo-Nonce"), c.ID, b)
		if !hmac.Equal([]byte(sig), []byte(resp.Header.Get("X-Aiapigo-Signature"))) {
			return nil, ErrRemote
		}
		var reply struct {
			OK     bool
			Result json.RawMessage
		}
		if json.Unmarshal(b, &reply) != nil || !reply.OK || len(reply.Result) == 0 {
			return nil, ErrRemote
		}
		return reply.Result, nil
	})
}
