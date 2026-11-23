// HTTP 会话与 CSRF（对齐 PHP 的 auth-session.php + csrf_helpers.php）。
//
// 与 PHP 的兼容策略：
//   - 会话不存 PHP 会话文件，改用本服务自己的签名 Cookie（HMAC）。
//     因为切换目录后若继续读写 PHP 会话文件，需要精确复刻 PHP 的 session 序列化格式，
//     风险远大于收益；用户重新登录一次即可，其余语义（空闲超时/独立 Cookie/CSRF）保持一致。
//   - 管理员与用户端使用不同 Cookie 名，与 PHP 的 APIGWADMIN / APIGWUSER 对应，
//     同一浏览器可同时登录两种身份且互不影响。
//   - CSRF token 与会话绑定，写操作必须带 X-CSRF-Token 头。
package httpsrv

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"aiapigo/internal/app"
	"aiapigo/internal/password"
)

const (
	adminCookieName = "APIGWADMIN_GO"
	userCookieName  = "APIGWUSER_GO"
	cookieMaxAge    = 0 // 会话 Cookie
)

// sessionStore 内存会话存储。
//
// 单实例部署（与 PHP 的 FPM 单机一致）足够；多实例时需换 Redis。
// 这里明确用内存而不是 Redis：会话是短生命周期数据，且切换后要求「重新登录一次」，
// 不存在跨实例共享的硬需求；用 Redis 反而引入额外的失效/清理责任。
type sessionStore struct {
	mu   sync.RWMutex
	data map[string]*session
}

type session struct {
	UID        int
	Name       string
	CSRF       string
	LastActive time.Time
	Kind       string // "admin" | "user"
}

func newSessionStore() *sessionStore {
	s := &sessionStore{data: make(map[string]*session)}
	go s.gcLoop()
	return s
}

// gcLoop 定期清理过期会话（空闲超时由调用方判定，这里只防内存泄漏）
func (s *sessionStore) gcLoop() {
	ticker := time.NewTicker(10 * time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		cutoff := time.Now().Add(-24 * time.Hour)
		s.mu.Lock()
		for id, sess := range s.data {
			if sess.LastActive.Before(cutoff) {
				delete(s.data, id)
			}
		}
		s.mu.Unlock()
	}
}

func (s *sessionStore) create(uid int, name, kind string) (*session, string) {
	id := randomHex(32)
	sess := &session{
		UID: uid, Name: name, Kind: kind,
		CSRF: randomHex(16), LastActive: time.Now(),
	}
	s.mu.Lock()
	s.data[id] = sess
	s.mu.Unlock()
	return sess, id
}

func (s *sessionStore) get(id string) (*session, bool) {
	s.mu.RLock()
	sess, ok := s.data[id]
	s.mu.RUnlock()
	return sess, ok
}

func (s *sessionStore) del(id string) {
	s.mu.Lock()
	delete(s.data, id)
	s.mu.Unlock()
}

// touch 续期并返回是否仍在有效期内
func (s *sessionStore) touch(id string, timeoutMin int) (*session, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.data[id]
	if !ok {
		return nil, false
	}
	now := time.Now()
	if timeoutMin > 0 && now.Sub(sess.LastActive) > time.Duration(timeoutMin)*time.Minute {
		delete(s.data, id)
		return nil, false
	}
	sess.LastActive = now
	return sess, true
}

func randomHex(n int) string {
	b := make([]byte, n/2)
	if _, err := rand.Read(b); err != nil {
		// 退化：用时间戳（不应发生）
		return hex.EncodeToString([]byte(strconv.FormatInt(time.Now().UnixNano(), 10)))
	}
	return hex.EncodeToString(b)
}

// ---------------------------------------------------------------- 会话读取/写入

// currentSession 取当前会话
func (s *Server) currentSession(r *http.Request, kind string) (*session, string, bool) {
	cookieName := userCookieName
	if kind == "admin" {
		cookieName = adminCookieName
	}
	c, err := r.Cookie(cookieName)
	if err != nil || c.Value == "" {
		return nil, "", false
	}
	timeout := s.App.SettingInt("session_idle_timeout", 0)
	sess, ok := s.sess.touch(c.Value, timeout)
	if !ok {
		return nil, "", false
	}
	return sess, c.Value, true
}

// setSessionCookie 写会话 Cookie（HttpOnly + SameSite=Lax；HTTPS 时加 Secure）
func setSessionCookie(w http.ResponseWriter, r *http.Request, kind, id string) {
	name := userCookieName
	if kind == "admin" {
		name = adminCookieName
	}
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    id,
		Path:     "/",
		MaxAge:   cookieMaxAge,
		HttpOnly: true,
		Secure:   requestIsHTTPS(r),
		SameSite: http.SameSiteLaxMode,
	})
}

func clearSessionCookie(w http.ResponseWriter, r *http.Request, kind string) {
	name := userCookieName
	if kind == "admin" {
		name = adminCookieName
	}
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   requestIsHTTPS(r),
		SameSite: http.SameSiteLaxMode,
	})
}

// requestIsHTTPS 是否 HTTPS（决定 Cookie 的 Secure 属性）
//
// 判定顺序：
//  1. TLS 直连 —— 服务自己终结 TLS 时成立
//  2. 本机反代（nginx proxy_pass 到 127.0.0.1）传来的 X-Forwarded-Proto
//  3. Cloudflare 回源（CF-Connecting-IP / CF-Ray + X-Forwarded-Proto）
//
// 为什么第 2 条要加：本机 nginx 反代后 r.TLS 恒为 nil、也没有 CF 头，
// 早期实现只认 CF，导致站点即使配了 HTTPS，Cookie 的 Secure 也永远是 false
// ——相当于在 HTTPS 站点上放弃了「禁止明文回传会话 Cookie」这层保护。
// 只信任**来自回环地址**（即本机反代）的该头：外部请求无法伪造 RemoteAddr，
// 因此不会出现「攻击者自己带 X-Forwarded-Proto: https 骗出 Secure 头」的问题。
func requestIsHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	proto := r.Header.Get("X-Forwarded-Proto")
	if !strings.EqualFold(proto, "https") {
		return false
	}
	// CF 回源
	if r.Header.Get("CF-Connecting-IP") != "" || r.Header.Get("CF-Ray") != "" {
		return true
	}
	// 本机反代（nginx proxy_pass 127.0.0.1）
	return isLoopbackIP(app.IPNormalize(r.RemoteAddr))
}

// checkCSRF 校验写操作 CSRF
func checkCSRF(r *http.Request, sess *session) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return true
	}
	sent := r.Header.Get("X-CSRF-Token")
	if sent == "" || sess == nil {
		return false
	}
	return hmac.Equal([]byte(sent), []byte(sess.CSRF))
}

// ---------------------------------------------------------------- 密码

// VerifyPassword 校验密码（自动识别 Argon2id / bcrypt）
func VerifyPassword(encoded, plain string) (bool, error) {
	return password.Verify(plain, encoded)
}

// HashPassword 生成 Argon2id hash（新密码一律用 Argon2id）
func HashPassword(plain string) (string, error) {
	return password.HashArgon2id(plain)
}

var _ = base64.StdEncoding
var _ = sha256.Sum256
var _ = app.FmtMoney
