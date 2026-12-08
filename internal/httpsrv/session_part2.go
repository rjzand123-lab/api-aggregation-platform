// 本文件由 session.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"aiapigo/internal/app"
	"aiapigo/internal/password"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"strings"
)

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
