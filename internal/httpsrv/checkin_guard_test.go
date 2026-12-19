package httpsrv

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

func TestCheckinGuardIssueAndVerify(t *testing.T) {
	g := newCheckinGuard()
	ticket, keyHex, _ := g.issue(7)
	if ticket == "" || keyHex == "" {
		t.Fatal("应签发票据与签名密钥")
	}
	now := time.Now()
	ts := strconv.FormatInt(now.Unix(), 10)
	nonce := "0123456789abcdef0123456789abcdef"
	trail := "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"
	canonical := checkinCanonicalRoute + ts + "\n" + nonce + "\n" + ticket + "\n" +
		"2000" + "\n" + "5" + "\n" + trail
	mac := hmac.New(sha256.New, mustHex(t, keyHex))
	mac.Write([]byte(canonical))
	sig := hex.EncodeToString(mac.Sum(nil))
	req := httptest.NewRequest("POST", "/api/user?route=checkin", nil)
	req.Host = "example.com"
	req.Header.Set("Origin", "http://example.com")
	body := map[string]any{
		"ticket": ticket, "ts": ts, "nonce": nonce, "trail": trail, "sig": sig,
		"dwell": 2000, "moves": 5,
	}
	if msg := g.verify(7, req, body); msg != "" {
		t.Fatalf("正确请求应通过，得到: %s", msg)
	}
	if msg := g.verify(7, req, body); msg == "" {
		t.Fatal("票据只能使用一次，重放必须拒绝")
	}
}

func TestCheckinGuardRejectsBadSignature(t *testing.T) {
	g := newCheckinGuard()
	ticket, _, _ := g.issue(7)
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	req := httptest.NewRequest("POST", "/api/user?route=checkin", nil)
	req.Host = "example.com"
	req.Header.Set("Origin", "http://example.com")
	body := map[string]any{
		"ticket": ticket, "ts": ts,
		"nonce": "0123456789abcdef0123456789abcdef",
		"trail": "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210",
		"sig":   "0000000000000000000000000000000000000000000000000000000000000000",
		"dwell": 2000, "moves": 5,
	}
	if msg := g.verify(7, req, body); msg == "" {
		t.Fatal("错误签名必须拒绝")
	}
}

func TestCheckinGuardRejectsOtherUserAndExpiredTicket(t *testing.T) {
	g := newCheckinGuard()
	ticket, keyHex, _ := g.issue(7)
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	nonce := "0123456789abcdef0123456789abcdef"
	trail := "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"
	canonical := checkinCanonicalRoute + ts + "\n" + nonce + "\n" + ticket + "\n" +
		"2000" + "\n" + "5" + "\n" + trail
	mac := hmac.New(sha256.New, mustHex(t, keyHex))
	mac.Write([]byte(canonical))
	sig := hex.EncodeToString(mac.Sum(nil))
	req := httptest.NewRequest("POST", "/api/user?route=checkin", nil)
	req.Host = "example.com"
	req.Header.Set("Origin", "http://example.com")
	body := map[string]any{
		"ticket": ticket, "ts": ts, "nonce": nonce, "trail": trail, "sig": sig,
		"dwell": 2000, "moves": 5,
	}
	if msg := g.verify(8, req, body); msg == "" {
		t.Fatal("票据绑定用户，他人使用必须拒绝")
	}
	g.tickets[ticket].exp = time.Now().Add(-time.Second)
	if msg := g.verify(7, req, body); msg == "" {
		t.Fatal("过期票据必须拒绝")
	}
}

func TestCheckinGuardRejectsBadBehaviorAndOrigin(t *testing.T) {
	g := newCheckinGuard()
	ticket, keyHex, _ := g.issue(7)
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	nonce := "0123456789abcdef0123456789abcdef"
	trail := "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"
	canonical := checkinCanonicalRoute + ts + "\n" + nonce + "\n" + ticket + "\n" +
		"2000" + "\n" + "5" + "\n" + trail
	mac := hmac.New(sha256.New, mustHex(t, keyHex))
	mac.Write([]byte(canonical))
	sig := hex.EncodeToString(mac.Sum(nil))
	body := map[string]any{
		"ticket": ticket, "ts": ts, "nonce": nonce, "trail": trail, "sig": sig,
		"dwell": 2000, "moves": 5,
	}
	req := httptest.NewRequest("POST", "/api/user?route=checkin", nil)
	req.Host = "example.com"
	req.Header.Set("Origin", "http://evil.example")
	if msg := g.verify(7, req, body); msg == "" {
		t.Fatal("跨站来源必须拒绝")
	}
	req2 := httptest.NewRequest("POST", "/api/user?route=checkin", nil)
	req2.Host = "example.com"
	req2.Header.Set("Origin", "http://example.com")
	body2 := map[string]any{
		"ticket": ticket, "ts": ts, "nonce": nonce, "trail": trail, "sig": sig,
		"dwell": 10, "moves": 5,
	}
	if msg := g.verify(7, req2, body2); msg == "" {
		t.Fatal("停留时间过短必须拒绝")
	}
}

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
