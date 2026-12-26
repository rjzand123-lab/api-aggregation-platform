// 本地用户系统存储层：验证码、访问令牌、应用密钥、邮件发送。
package app

import (
	"aiapigo/internal/mydb"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"
)

// UserAuthCode 一条验证码记录
type UserAuthCode struct {
	ID        int
	Email     string
	Type      string
	Code      string
	Data      string
	Attempts  int
	Used      int
	ExpiresAt time.Time
}

// UserAuthToken 一条访问令牌
type UserAuthToken struct {
	ID        int
	UserID    int
	TokenHash string
	ExpiresAt time.Time
}

// UserAuthCodeTTL 验证码有效期
func (a *App) UserAuthCodeTTL() time.Duration {
	m := a.SettingInt("user_auth_code_expire_minutes", 5)
	if m <= 0 {
		m = 5
	}
	return time.Duration(m) * time.Minute
}

// UserAuthCodeRateSeconds 同一邮箱验证码发送间隔
func (a *App) UserAuthCodeRateSeconds() int {
	n := a.SettingInt("user_auth_code_rate_seconds", 60)
	if n <= 0 {
		n = 60
	}
	return n
}

// UserAuthCodeMaxAttempts 验证码最大尝试次数
func (a *App) UserAuthCodeMaxAttempts() int {
	n := a.SettingInt("user_auth_code_max_attempts", 5)
	if n <= 0 {
		n = 5
	}
	return n
}

// UserAuthTokenTTL 访问令牌有效期
func (a *App) UserAuthTokenTTL() time.Duration {
	h := a.SettingInt("user_auth_token_expire_hours", 24)
	if h <= 0 {
		h = 24
	}
	return time.Duration(h) * time.Hour
}

// UserAuthMode 用户系统模式：local=本地实现，remote=远程认证平台
func (a *App) UserAuthMode() string {
	if strings.TrimSpace(a.SettingGet("user_auth_mode", "local")) == "remote" {
		return "remote"
	}
	return "local"
}

// UserAuthRemoteURL 远程认证平台地址（仅 remote 模式使用）
func (a *App) UserAuthRemoteURL() string {
	return strings.TrimSpace(a.SettingGet("user_auth_remote_url", "http://192.168.2.4:88"))
}

// UserAuthRemoteKey 远程认证平台 API Key（仅 remote 模式使用，v2 密文先解密）
func (a *App) UserAuthRemoteKey() string {
	raw := strings.TrimSpace(a.SettingGet("user_auth_remote_key", ""))
	if raw == "" {
		return ""
	}
	return strings.TrimSpace(a.KeyDecrypt(raw))
}

// RandomDigits 生成 n 位数字验证码（crypto/rand）
func RandomDigits(n int) (string, error) {
	if n <= 0 {
		n = 6
	}
	var b strings.Builder
	for i := 0; i < n; i++ {
		num, err := rand.Int(rand.Reader, big.NewInt(10))
		if err != nil {
			return "", err
		}
		b.WriteByte(byte('0' + num.Int64()))
	}
	return b.String(), nil
}

// RandomToken 生成随机令牌（hex）
func RandomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// HashToken 令牌入库只存哈希
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// LatestUserAuthCode 取最新一条未使用且未过期的验证码
func (a *App) LatestUserAuthCode(email, typ string) (*UserAuthCode, error) {
	row, err := a.DB.QueryRow(
		"SELECT id, email, type, code, data, attempts, used, expires_at FROM user_auth_codes "+
			"WHERE email = ? AND type = ? AND used = 0 AND expires_at > NOW() ORDER BY id DESC LIMIT 1",
		email, typ)
	if err != nil {
		if errors.Is(err, mydb.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return userAuthCodeFromRow(row), nil
}

// UserAuthCodeCooldown 该邮箱距离下次可发验证码的剩余秒数
func (a *App) UserAuthCodeCooldown(email string) int {
	row, err := a.DB.QueryRow(
		"SELECT created_at FROM user_auth_codes WHERE email = ? ORDER BY id DESC LIMIT 1", email)
	if err != nil || row == nil {
		return 0
	}
	ts, err := parseDBTime(strOfAny(row["created_at"]))
	if err != nil {
		return 0
	}
	elapsed := int(time.Since(ts).Seconds())
	if elapsed < 0 {
		elapsed = 0
	}
	wait := a.UserAuthCodeRateSeconds() - elapsed
	if wait < 0 {
		wait = 0
	}
	return wait
}

// SaveUserAuthCode 保存一条验证码
func (a *App) SaveUserAuthCode(email, typ, code, data string) error {
	_, _, err := a.DB.Exec(
		"INSERT INTO user_auth_codes (email, type, code, data, attempts, used, expires_at) VALUES (?,?,?,?,0,0,?)",
		email, typ, code, data, a.Now().Add(a.UserAuthCodeTTL()).Format("2006-01-02 15:04:05"))
	return err
}

// ConsumeUserAuthCode 校验并消费验证码；返回 (记录, 错误文案, 错误)
func (a *App) ConsumeUserAuthCode(email, typ, code string) (*UserAuthCode, string, error) {
	rec, err := a.LatestUserAuthCode(email, typ)
	if err != nil {
		return nil, "", err
	}
	if rec == nil {
		return nil, "验证码错误或已过期", nil
	}
	maxAttempts := a.UserAuthCodeMaxAttempts()
	if rec.Attempts >= maxAttempts {
		a.DB.Exec("UPDATE user_auth_codes SET used = 1 WHERE id = ?", rec.ID)
		return nil, "验证码尝试次数过多，已失效", nil
	}
	if subtle.ConstantTimeCompare([]byte(rec.Code), []byte(code)) != 1 {
		a.DB.Exec("UPDATE user_auth_codes SET attempts = attempts + 1 WHERE id = ?", rec.ID)
		return nil, "验证码错误", nil
	}
	affected, _, err := a.DB.Exec("UPDATE user_auth_codes SET used = 1 WHERE id = ? AND used = 0", rec.ID)
	if err != nil {
		return nil, "", err
	}
	if affected == 0 {
		return nil, "验证码已使用", nil
	}
	return rec, "", nil
}

// IssueUserAuthToken 签发访问令牌（返回明文与过期时间）
func (a *App) IssueUserAuthToken(userID int) (string, time.Time, error) {
	token, err := RandomToken(32)
	if err != nil {
		return "", time.Time{}, err
	}
	exp := a.Now().Add(a.UserAuthTokenTTL())
	_, _, err = a.DB.Exec(
		"INSERT INTO user_auth_tokens (user_id, token_hash, expires_at) VALUES (?,?,?)",
		userID, HashToken(token), exp.Format("2006-01-02 15:04:05"))
	if err != nil {
		return "", time.Time{}, err
	}
	return token, exp, nil
}

// UserByAuthToken 通过访问令牌取用户（未过期且状态正常）
func (a *App) UserByAuthToken(token string) (map[string]any, error) {
	row, err := a.DB.QueryRow(
		"SELECT u.* FROM user_auth_tokens t JOIN users u ON u.id = t.user_id "+
			"WHERE t.token_hash = ? AND t.expires_at > NOW() LIMIT 1", HashToken(token))
	if err != nil {
		if errors.Is(err, mydb.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return row, nil
}

// RevokeUserAuthTokens 清掉某用户全部访问令牌（改密/重置密码时）
func (a *App) RevokeUserAuthTokens(userID int) {
	a.DB.Exec("DELETE FROM user_auth_tokens WHERE user_id = ?", userID)
}

// GenAppAPIKey 生成应用 API Key（返回 prefix、secret、完整 key）
func GenAppAPIKey() (prefix, secret, fullKey string, err error) {
	p, err := RandomToken(6)
	if err != nil {
		return "", "", "", err
	}
	s, err := RandomToken(16)
	if err != nil {
		return "", "", "", err
	}
	prefix = "pk_" + p
	secret = "secret_" + s
	return prefix, secret, prefix + "." + secret, nil
}

// userAuthSignature 计算应用接口签名（POST 与 GET 同一口径，nonce 必填）：
// ts + "." + nonce + "." + body。ts 与 nonce 都进签名串，改任一个都会验签失败。
//
// 阶段 7 T7.14：此前 GET 走 ts+"."+body（无 nonce），同一签名 300s 内可重放；
// 现在不再给「空 nonce」留分支——非空校验由调用方与 NonceValid 承担。
func userAuthSignature(secret, ts, nonce, body string) string {
	base := ts + "." + nonce + "." + body
	mac := hmac.New(sha512.New, []byte(secret))
	mac.Write([]byte(base))
	return hex.EncodeToString(mac.Sum(nil))
}

// verifySigTimeAndNonce 校验签名头的时间窗与 nonce 形态（GET/POST 共用）。
// 返回非空错误串即拒绝，调用方直接作为 zh 文案回给客户端。
func verifySigTimeAndNonce(ts, nonce string, now int64) string {
	tsNum, err := strconv.ParseInt(strings.TrimSpace(ts), 10, 64)
	if err != nil || absInt64(now-tsNum) > SignatureWindowSeconds {
		return "签名已过期"
	}
	if !NonceValid(nonce) {
		return "缺少或非法的 nonce（防重放）"
	}
	return ""
}

// VerifyUserAuthSignature 校验应用 API Key 的 HMAC 签名、时间窗与所需权限
func (a *App) VerifyUserAuthSignature(prefix, sigHeader, body, needPerm string) (bool, string) {
	row, err := a.DB.QueryRow(
		"SELECT secret, status, expires_at, permissions FROM app_api_keys WHERE prefix = ? LIMIT 1", prefix)
	if err != nil || row == nil {
		return false, "API Key 无效"
	}
	if intOfAny(row, "status") != 1 {
		return false, "API Key 已停用"
	}
	if exp := strOfAny(row["expires_at"]); exp != "" {
		if t, err := parseDBTime(exp); err == nil && time.Now().After(t) {
			return false, "API Key 已过期"
		}
	}
	if needPerm != "" && !appKeyHasPerm(strOfAny(row["permissions"]), needPerm) {
		return false, "无权访问此接口"
	}
	secret := a.KeyDecrypt(strOfAny(row["secret"]))
	if secret == "" {
		return false, "API Key 无效"
	}
	ts, nonce, v1, ok := parseSignatureHeader(sigHeader)
	if !ok {
		return false, "签名格式错误"
	}
	if msg := verifySigTimeAndNonce(ts, nonce, time.Now().Unix()); msg != "" {
		return false, msg
	}
	expected := userAuthSignature(secret, ts, nonce, body)
	if subtle.ConstantTimeCompare([]byte(expected), []byte(v1)) != 1 {
		return false, "签名验证失败"
	}
	if msg := a.consumeAuthNonce(prefix, nonce); msg != "" {
		return false, msg
	}
	return true, ""
}

// consumeAuthNonce 一次性占用 nonce（DB used_nonces 主键冲突即拒绝）。
// 验签通过后才占用：无效签名不能白占别人的 nonce 造成「被抢注」。
func (a *App) consumeAuthNonce(prefix, nonce string) string {
	if err := a.ConsumeNonce("userauth:"+prefix, nonce); err != nil {
		return "Nonce 已使用"
	}
	return ""
}

// VerifyConfiguredRemoteSignature 远端模式下用已配置的远端 API Key 验签，供远端不可用时本地接手。
func (a *App) VerifyConfiguredRemoteSignature(prefix, sigHeader, body string) (bool, string) {
	rp, secret, ok := a.RemoteAuthKeyParts()
	if !ok || prefix != rp {
		return false, ""
	}
	ts, nonce, v1, ok := parseSignatureHeader(sigHeader)
	if !ok {
		return false, "签名格式错误"
	}
	if msg := verifySigTimeAndNonce(ts, nonce, time.Now().Unix()); msg != "" {
		return false, msg
	}
	expected := userAuthSignature(secret, ts, nonce, body)
	if subtle.ConstantTimeCompare([]byte(expected), []byte(v1)) != 1 {
		return false, "签名验证失败"
	}
	if msg := a.consumeAuthNonce(prefix, nonce); msg != "" {
		return false, msg
	}
	return true, ""
}

// ParseSigHeader 解析 X-Signature（供 http 层复用）
func ParseSigHeader(v string) (ts, nonce, v1 string, ok bool) {
	return parseSignatureHeader(v)
}

func appKeyHasPerm(permsJSON, want string) bool {
	var arr []string
	if err := json.Unmarshal([]byte(permsJSON), &arr); err != nil {
		return false
	}
	for _, p := range arr {
		if p == want {
			return true
		}
	}
	return false
}

func parseSignatureHeader(v string) (ts, nonce, v1 string, ok bool) {
	parts := strings.Split(v, ",")
	for _, p := range parts {
		kv := strings.SplitN(strings.TrimSpace(p), "=", 2)
		if len(kv) != 2 {
			continue
		}
		switch kv[0] {
		case "t":
			ts = kv[1]
		case "nonce":
			nonce = kv[1]
		case "v1":
			v1 = kv[1]
		}
	}
	return ts, nonce, v1, ts != "" && v1 != ""
}

func absInt64(n int64) int64 {
	if n < 0 {
		return -n
	}
	return n
}

func parseDBTime(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, errors.New("empty time")
	}
	for _, layout := range []string{"2006-01-02 15:04:05", time.RFC3339, "2006-01-02T15:04:05Z07:00"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("无法解析时间: %s", s)
}

func strOfAny(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

func intOfAny(m map[string]any, k string) int {
	v, ok := m[k]
	if !ok || v == nil {
		return 0
	}
	switch t := v.(type) {
	case int:
		return t
	case int64:
		return int(t)
	case float64:
		return int(t)
	case string:
		n, _ := strconv.Atoi(t)
		return n
	}
	return 0
}

func userAuthCodeFromRow(row map[string]any) *UserAuthCode {
	if row == nil {
		return nil
	}
	exp, _ := parseDBTime(strOfAny(row["expires_at"]))
	return &UserAuthCode{
		ID:        intOfAny(row, "id"),
		Email:     strOfAny(row["email"]),
		Type:      strOfAny(row["type"]),
		Code:      strOfAny(row["code"]),
		Data:      strOfAny(row["data"]),
		Attempts:  intOfAny(row, "attempts"),
		Used:      intOfAny(row, "used"),
		ExpiresAt: exp,
	}
}
