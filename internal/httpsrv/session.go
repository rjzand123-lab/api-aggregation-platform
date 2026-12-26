// HTTP 会话与 CSRF（对齐 PHP 的 auth-session.php + csrf_helpers.php）。
// 会话走本服务自己的 Cookie（HMAC），两端用不同 Cookie 名可同时登录互不影响；
// CSRF token 与会话绑定，写操作必须带 X-CSRF-Token 头。
package httpsrv

import (
	"aiapigo/internal/app"
	"aiapigo/internal/password"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	adminCookieName = "APIGWADMIN_GO"
	userCookieName  = "APIGWUSER_GO"
	cookieMaxAge    = 0 // 会话 Cookie
)

// sessionStore supports single-process memory or a Redis backend.
type sessionStore struct {
	remote *sharedSessions
	mu     sync.RWMutex
	data   map[string]*session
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
	if s.remote != nil {
		if !s.remote.save(id, sess) {
			return nil, ""
		}
		return sess, id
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
	if s.remote != nil {
		return s.remote.read(id, "get", s.remote.idle())
	}
	s.mu.RLock()
	sess, ok := s.data[id]
	s.mu.RUnlock()
	return sess, ok
}

func (s *sessionStore) del(id string) {
	if s.remote != nil {
		_, _ = s.remote.run("delete", id, 0, "", "", 0)
		return
	}
	s.mu.Lock()
	delete(s.data, id)
	s.mu.Unlock()
}

// delByUID 删除某账号在指定端的全部会话，返回删除条数；keepID 非空时保留该会话。
// 这是「按管理员清理会话」的唯一入口，用于表达「改密后旧 Cookie 作废」。
func (s *sessionStore) delByUID(uid int, kind, keepID string) int {
	if s.remote != nil {
		v, _ := s.remote.run("revoke", keepID, uid, kind, "", 0)
		n, _ := v.(int64)
		return int(n)
	}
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
	if s.remote != nil {
		return s.remote.read(id, "touch", timeoutMin)
	}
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
	copy := *sess
	return &copy, true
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
	if !ok || sess.Kind != kind {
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

// ---- 合并自 session_part2.go ----

// 本文件由 session.go 按职责拆分而来（原文件超 200 行硬上限）。

// requestIsHTTPS 是否 HTTPS（决定 Cookie 的 Secure 属性）
// 详细决策记录已移入知识库与提交说明。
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

// upgradePassHashTable 允许升级的表名白名单。
// 表名会拼进 SQL，只能来自这张白名单，绝不接受外部输入。
var upgradePassHashTable = map[string]bool{"users": true, "admins": true}

// UpgradePasswordIfNeeded 登录成功后的平滑升级：旧 bcrypt 换成 Argon2id。
//
// 判据是哈希串自己的开头（见 password.NeedsUpgrade）：已是最新算法直接返回，
// 既不重算哈希也不写库，所以新账号每次登录没有额外开销。
// 升级失败不阻断登录——密码已经校验通过，升级只是顺手做，下次登录还会再试。
func (s *Server) UpgradePasswordIfNeeded(table string, id int, plain, encoded string) {
	if !upgradePassHashTable[table] || id <= 0 {
		return
	}
	if !password.NeedsUpgrade(encoded) {
		return
	}
	h, herr := HashPassword(plain)
	if herr != nil {
		return
	}
	s.App.DB.Exec("UPDATE "+table+" SET pass_hash = ? WHERE id = ?", h, id)
}

var _ = base64.StdEncoding
var _ = sha256.Sum256
var _ = app.FmtMoney
