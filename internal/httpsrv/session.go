// HTTP 会话与 CSRF（对齐 PHP 的 auth-session.php + csrf_helpers.php）。
// 会话走本服务自己的 Cookie（HMAC），两端用不同 Cookie 名可同时登录互不影响；
// CSRF token 与会话绑定，写操作必须带 X-CSRF-Token 头。
package httpsrv

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"sync"
	"time"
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
	if uid > 0 {
		// 同一账号同一端只保留最新登录：后登录顶掉先登录，旧窗口下次请求即 401。
		for oldID, old := range s.data {
			if old != nil && old.UID == uid && old.Kind == kind {
				delete(s.data, oldID)
			}
		}
	}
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

// delByUID 删除某账号在指定端的全部会话，返回删除条数；keepID 非空时保留该会话。
// 这是「按管理员清理会话」的唯一入口，用于表达「改密后旧 Cookie 作废」。
func (s *sessionStore) delByUID(uid int, kind, keepID string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for id, sess := range s.data {
		if sess == nil || sess.UID != uid || sess.Kind != kind || id == keepID {
			continue
		}
		delete(s.data, id)
		n++
	}
	return n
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

// randomHex 生成 n 个十六进制字符的随机串（会话 id / CSRF / 客户端密钥 / 卡密码共用）。
// 熵源失败时直接 panic（fail-closed），绝不返回可预测的会话 id。
func randomHex(n int) string {
	b := make([]byte, n/2)
	if _, err := rand.Read(b); err != nil {
		panic("crypto/rand 不可用（生成随机串失败）：" + err.Error())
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
	sess, ok := s.sess.touch(c.Value, s.sessionIdleTimeoutMin())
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
