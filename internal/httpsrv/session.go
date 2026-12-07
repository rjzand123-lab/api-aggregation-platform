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

// delByUID 删除某账号在指定端的全部会话，返回删除条数。
//
// keepID 非空时保留该会话（改密后保留「当前这次操作」的会话，只踢掉其它会话）。
// 这是「按管理员清理会话」的唯一入口：管理员改密、被停用/删除时，内存会话表
// 没有 uid→session 索引就找不到旧会话；adminAlive 只保证「账号仍启用」，
// 无法表达「改密后旧 Cookie 作废」这层语义。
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
//
// 熵源失败时**直接 panic，绝不返回可预测值**：旧实现在 rand.Read 失败时退化为
// 「纳秒时间戳的十六进制」，会话 id 与 CSRF token 都变得可枚举，而返回值看起来
// 完全合法、没有任何告警——这正是 install_part2.go 注释里写的「生成弱密码比失败
// 更危险」。这里与安装期同一口径（panic），由 HTTP handler 的 panic 兜底转 500，
// 即 fail-closed：宁可本次会话创建失败，也不发一个可预测的会话 id。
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
