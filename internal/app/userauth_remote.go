// 远端认证平台登录客户端（出站签名使用 HMAC-SHA512）。
package app

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const remoteAuthTimeout = 8 * time.Second

// RemoteAuthResultKind 远端登录结果分类。
type RemoteAuthResultKind int

const (
	// 零值必须是 Unavailable，避免未赋值的结果被误判为登录成功。
	RemoteAuthUnavailable RemoteAuthResultKind = iota
	RemoteAuthOK
	RemoteAuthBadCredential
	RemoteAuthDisabled
	RemoteAuthRateLimited
)

// RemoteAuthUser 远端登录成功返回的账号信息。
type RemoteAuthUser struct {
	UserID int64
	Email  string
}

// RemoteAuthResult 远端登录结果与分类。
type RemoteAuthResult struct {
	Kind    RemoteAuthResultKind
	User    RemoteAuthUser
	Message string
}

// RemoteAuthKeyParts 取完整远端 API Key 并拆成 prefix 与签名 secret。
func (a *App) RemoteAuthKeyParts() (prefix, secret string, ok bool) {
	return splitRemoteAuthKey(a.UserAuthRemoteKey())
}

func splitRemoteAuthKey(raw string) (prefix, secret string, ok bool) {
	raw = strings.TrimSpace(raw)
	prefix, secret, found := strings.Cut(raw, ".")
	prefix = strings.TrimSpace(prefix)
	secret = strings.TrimSpace(secret)
	if !found || prefix == "" || secret == "" {
		return "", "", false
	}
	return prefix, secret, true
}

func remoteAuthSignature(secret, ts, nonce, body string) string {
	base := ts + "." + body
	if nonce != "" {
		base = ts + "." + nonce + "." + body
	}
	m := hmac.New(sha512.New, []byte(secret))
	_, _ = m.Write([]byte(base))
	return hex.EncodeToString(m.Sum(nil))
}

// RemoteAuthLogin 用本站保存的远端 API Key 调用远端 /api/v1/auth/login。
func (a *App) RemoteAuthLogin(login, password, clientIP string) RemoteAuthResult {
	out, err := a.remoteAuthCall("/api/v1/auth/login", struct {
		Login    string `json:"login"`
		Password string `json:"password"`
	}{Login: login, Password: password}, clientIP)
	if err != nil {
		return RemoteAuthResult{Kind: RemoteAuthUnavailable, Message: "远端认证平台暂时不可用"}
	}
	return remoteAuthLoginResult(out)
}

func remoteAuthLogin(base, prefix, secret, login, password, clientIP string, client *http.Client) RemoteAuthResult {
	out, err := remoteAuthPost(base, prefix, secret, "/api/v1/auth/login", struct {
		Login    string `json:"login"`
		Password string `json:"password"`
	}{Login: login, Password: password}, clientIP, client)
	if err != nil {
		if errors.Is(err, errRemoteAuthRequest) {
			log.Printf("[remote-auth] 请求远端登录失败: %v", err)
		}
		return RemoteAuthResult{Kind: RemoteAuthUnavailable, Message: err.Error()}
	}
	return remoteAuthLoginResult(out)
}

// errRemoteAuthRequest 标记请求构造/网络层失败，调用方据此记录日志。
var errRemoteAuthRequest = errors.New("远端认证平台暂时不可用")

// remoteAuthResponse 远端认证平台统一响应。
type remoteAuthResponse struct {
	OK      bool
	Error   string
	Message string
	Data    map[string]any
}

// remoteAuthTarget 取远端平台地址与完整签名凭据；失败时已记日志。
func (a *App) remoteAuthTarget() (base, prefix, secret string, err error) {
	base = strings.TrimRight(a.UserAuthRemoteURL(), "/")
	if base == "" {
		log.Printf("[remote-auth] 未配置远端认证平台地址")
		return "", "", "", errors.New("远端认证平台地址未配置")
	}
	prefix, secret, ok := a.RemoteAuthKeyParts()
	if !ok {
		log.Printf("[remote-auth] 远端 API Key 不可用（需完整 prefix.secret）")
		return "", "", "", errors.New("远端 API Key 不可用")
	}
	return base, prefix, secret, nil
}

// remoteAuthCall 用本站保存的远端 API Key 签名调用平台接口。
func (a *App) remoteAuthCall(path string, payload any, clientIP string) (remoteAuthResponse, error) {
	base, prefix, secret, err := a.remoteAuthTarget()
	if err != nil {
		return remoteAuthResponse{}, err
	}
	return remoteAuthPost(base, prefix, secret, path, payload, clientIP, &http.Client{Timeout: remoteAuthTimeout})
}

// remoteAuthPost 签名并 POST 到平台；err 仅表示网络/协议层失败，业务错误在响应里。
func remoteAuthPost(base, prefix, secret, path string, payload any, clientIP string, client *http.Client) (remoteAuthResponse, error) {
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return remoteAuthResponse{}, errors.New("请求编码失败")
	}
	body := string(bodyBytes)
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	nonce, err := RandomToken(16)
	if err != nil {
		return remoteAuthResponse{}, errors.New("生成请求随机数失败")
	}
	req, err := http.NewRequest(http.MethodPost, strings.TrimRight(base, "/")+path, bytes.NewReader(bodyBytes))
	if err != nil {
		log.Printf("[remote-auth] 创建请求失败: %v", err)
		return remoteAuthResponse{}, errors.New("远端认证平台地址无效")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Api-Key", prefix)
	req.Header.Set("X-Signature", "t="+ts+",nonce="+nonce+",v1="+remoteAuthSignature(secret, ts, nonce, body))
	if ip := IPNormalize(clientIP); ip != "" {
		req.Header.Set("X-Forwarded-For", ip)
	}
	resp, err := client.Do(req)
	if err != nil {
		return remoteAuthResponse{}, fmt.Errorf("%w: %v", errRemoteAuthRequest, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return remoteAuthResponse{}, errors.New("远端认证平台响应异常")
	}
	var parsed struct {
		OK      bool           `json:"ok"`
		Error   string         `json:"error"`
		Message string         `json:"message"`
		Data    map[string]any `json:"data"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		log.Printf("[remote-auth] 响应不是合法 JSON（%s，HTTP %d）", path, resp.StatusCode)
		return remoteAuthResponse{}, errors.New("远端认证平台响应异常")
	}
	return remoteAuthResponse{OK: parsed.OK, Error: parsed.Error, Message: parsed.Message, Data: parsed.Data}, nil
}

// remoteAuthLoginResult 把平台登录响应归类。
func remoteAuthLoginResult(out remoteAuthResponse) RemoteAuthResult {
	userID := remoteAnyInt64(out.Data["user_id"])
	email := strings.ToLower(strings.TrimSpace(remoteAnyString(out.Data["email"])))
	if out.OK && userID > 0 && email != "" {
		return RemoteAuthResult{Kind: RemoteAuthOK, User: RemoteAuthUser{UserID: userID, Email: email}}
	}
	msg := remoteAuthErrorMessage(out)
	kind := classifyRemoteAuthFailure(msg)
	if kind == RemoteAuthUnavailable {
		log.Printf("[remote-auth] 远端登录未通过：%s", TruncRunesEllipsis(msg, 120))
	}
	return RemoteAuthResult{Kind: kind, Message: msg}
}

// remoteAuthBindResult 把平台注册/验证码响应的业务结果转成「错误文案（空=成功）」。
func remoteAuthBindResult(out remoteAuthResponse, err error) (string, error) {
	if err != nil {
		return "", err
	}
	if out.OK {
		return "", nil
	}
	return remoteAuthErrorMessage(out), nil
}

// remoteAuthSendBind 在平台注册并发送邮箱验证码（纯函数，便于测试）。
func remoteAuthSendBind(base, prefix, secret, email, password, username, clientIP string, client *http.Client) (string, error) {
	out, err := remoteAuthPost(base, prefix, secret, "/api/v1/auth/register", struct {
		Email    string `json:"email"`
		Password string `json:"password"`
		Username string `json:"username"`
	}{Email: email, Password: password, Username: username}, clientIP, client)
	return remoteAuthBindResult(out, err)
}

// remoteAuthVerifyBind 校验平台验证码并完成平台注册（纯函数，便于测试）。
func remoteAuthVerifyBind(base, prefix, secret, email, code, clientIP string, client *http.Client) (string, error) {
	out, err := remoteAuthPost(base, prefix, secret, "/api/v1/auth/verify-mfa", struct {
		Email string `json:"email"`
		Code  string `json:"code"`
		Type  string `json:"type"`
	}{Email: email, Code: code, Type: "register"}, clientIP, client)
	return remoteAuthBindResult(out, err)
}

// RemoteAuthSendBindCode 在平台注册并发送邮箱验证码；返回平台错误文案（空=成功）。
func (a *App) RemoteAuthSendBindCode(email, password, username string) (string, error) {
	base, prefix, secret, err := a.remoteAuthTarget()
	if err != nil {
		return "", err
	}
	return remoteAuthSendBind(base, prefix, secret, email, password, username, "", &http.Client{Timeout: remoteAuthTimeout})
}

// RemoteAuthVerifyBindCode 校验平台验证码并完成平台注册；返回平台错误文案（空=成功）。
func (a *App) RemoteAuthVerifyBindCode(email, code string) (string, error) {
	base, prefix, secret, err := a.remoteAuthTarget()
	if err != nil {
		return "", err
	}
	return remoteAuthVerifyBind(base, prefix, secret, email, code, "", &http.Client{Timeout: remoteAuthTimeout})
}

// RemoteAuthPasswordRejected 平台注册返回的文案是否属于密码策略不通过。
func RemoteAuthPasswordRejected(msg string) bool {
	return strings.Contains(msg, "密码至少") || strings.Contains(msg, "密码过长") || strings.Contains(msg, "密码必须")
}

func remoteAuthErrorMessage(out remoteAuthResponse) string {
	msg := strings.TrimSpace(out.Error)
	if msg == "" {
		msg = strings.TrimSpace(out.Message)
	}
	return msg
}

func remoteAnyString(v any) string {
	s, _ := v.(string)
	return s
}

func remoteAnyInt64(v any) int64 {
	switch t := v.(type) {
	case float64:
		return int64(t)
	case int64:
		return t
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(t), 10, 64)
		return n
	}
	return 0
}

func classifyRemoteAuthFailure(msg string) RemoteAuthResultKind {
	switch {
	case strings.Contains(msg, "账户已被禁用"), strings.Contains(msg, "账户异常"):
		return RemoteAuthDisabled
	case strings.Contains(msg, "登录尝试过多"):
		return RemoteAuthRateLimited
	case strings.Contains(msg, "邮箱/用户名或密码错误"):
		return RemoteAuthBadCredential
	default:
		return RemoteAuthUnavailable
	}
}
