// 签到防护：一次性票据 + 请求签名 + 行为特征（不做人机验证）。
//
// 票据只存进程内存：重启后失效，用户刷新页面重取即可；抓包抄走的票用完即作废。
// 签名密钥随票据一次性下发（浏览器端计算 HMAC-SHA256），只提高脚本门槛，
// 真正防重放靠票据单次消费 + nonce/轨迹摘要去重。
package httpsrv

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	checkinTicketTTL      = 120 * time.Second
	checkinSignWindow     = 300 * time.Second
	checkinMinDwellMs     = 1500
	checkinMinMoves       = 3
	checkinMaxTicketsUID  = 5
	checkinGuardFailText  = "签到请求已失效，请刷新页面重试"
	checkinCanonicalRoute = "POST\n/api/user?route=checkin\n"
)

type checkinTicket struct {
	uid int
	key []byte
	exp time.Time
}

type checkinGuard struct {
	mu        sync.Mutex
	tickets   map[string]*checkinTicket
	nonces    map[string]time.Time
	trails    map[string]time.Time
	lastSweep time.Time
}

func newCheckinGuard() *checkinGuard {
	return &checkinGuard{
		tickets: make(map[string]*checkinTicket),
		nonces:  make(map[string]time.Time),
		trails:  make(map[string]time.Time),
	}
}

// sweepLocked 每分钟清一次过期项；调用方必须已持有 g.mu。
func (g *checkinGuard) sweepLocked(now time.Time) {
	if now.Sub(g.lastSweep) < time.Minute {
		return
	}
	g.lastSweep = now
	for k, tk := range g.tickets {
		if now.After(tk.exp) {
			delete(g.tickets, k)
		}
	}
	for k, exp := range g.nonces {
		if now.After(exp) {
			delete(g.nonces, k)
		}
	}
	for k, exp := range g.trails {
		if now.After(exp) {
			delete(g.trails, k)
		}
	}
}

// issue 给 uid 发一张一次性票据和配套签名密钥（返回 hex）。
func (g *checkinGuard) issue(uid int) (ticket, key string, ttlSec int) {
	now := time.Now()
	g.mu.Lock()
	defer g.mu.Unlock()
	g.sweepLocked(now)
	// 同一用户最多保留若干张未用票据，超出时丢最早过期的。
	own := make([]string, 0, checkinMaxTicketsUID+1)
	for t, tk := range g.tickets {
		if tk.uid == uid {
			own = append(own, t)
		}
	}
	if len(own) >= checkinMaxTicketsUID {
		oldest := own[0]
		for _, t := range own[1:] {
			if g.tickets[t].exp.Before(g.tickets[oldest].exp) {
				oldest = t
			}
		}
		delete(g.tickets, oldest)
	}
	kb := make([]byte, 32)
	if _, err := rand.Read(kb); err != nil {
		panic("crypto/rand 不可用（签到票据生成失败）：" + err.Error())
	}
	ticket = randomHex(32)
	g.tickets[ticket] = &checkinTicket{uid: uid, key: kb, exp: now.Add(checkinTicketTTL)}
	return ticket, hex.EncodeToString(kb), int(checkinTicketTTL / time.Second)
}

// verify 校验签到请求；通过后消费票据、nonce 与轨迹摘要，返回空串。
func (g *checkinGuard) verify(uid int, r *http.Request, body map[string]any) string {
	ticket := strOf(body, "ticket")
	ts := strOf(body, "ts")
	nonce := strOf(body, "nonce")
	trail := strOf(body, "trail")
	sig := strOf(body, "sig")
	dwell := intOfAny(body, "dwell")
	moves := intOfAny(body, "moves")
	if ticket == "" || !isHexLen(ticket, 32) || !isHexLen(nonce, 32) || !isHexLen(trail, 64) || !isHexLen(sig, 64) {
		return checkinGuardFailText
	}
	tsNum, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return checkinGuardFailText
	}
	now := time.Now()
	if d := now.Sub(time.Unix(tsNum, 0)); d > checkinSignWindow || d < -checkinSignWindow {
		return checkinGuardFailText
	}
	if dwell < checkinMinDwellMs || moves < checkinMinMoves || !sameOriginRequest(r) {
		return checkinGuardFailText
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.sweepLocked(now)
	tk := g.tickets[ticket]
	if tk == nil || tk.uid != uid || now.After(tk.exp) {
		return checkinGuardFailText
	}
	if _, used := g.nonces[nonce]; used {
		return checkinGuardFailText
	}
	if _, seen := g.trails[trail]; seen {
		return checkinGuardFailText
	}
	canonical := checkinCanonicalRoute + ts + "\n" + nonce + "\n" + ticket + "\n" +
		strconv.Itoa(dwell) + "\n" + strconv.Itoa(moves) + "\n" + trail
	mac := hmac.New(sha256.New, tk.key)
	mac.Write([]byte(canonical))
	want := hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(want), []byte(sig)) {
		return checkinGuardFailText
	}
	delete(g.tickets, ticket)
	g.nonces[nonce] = now.Add(checkinSignWindow)
	g.trails[trail] = now.Add(10 * time.Minute)
	return ""
}

func isHexLen(s string, n int) bool {
	if len(s) != n {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// sameOriginRequest 请求必须来自本站页面（Origin 优先，缺省看 Referer）。
func sameOriginRequest(r *http.Request) bool {
	ref := r.Header.Get("Origin")
	if ref == "" {
		ref = r.Header.Get("Referer")
	}
	if ref == "" {
		return false
	}
	u, err := url.Parse(ref)
	if err != nil || u.Host == "" {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}
