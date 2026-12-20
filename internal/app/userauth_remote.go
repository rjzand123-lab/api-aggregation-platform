// 远端认证平台登录客户端（出站签名使用 HMAC-SHA512）。
package app

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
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
	base := strings.TrimRight(a.UserAuthRemoteURL(), "/")
	if base == "" {
		log.Printf("[remote-auth] 未配置远端认证平台地址")
		return RemoteAuthResult{Kind: RemoteAuthUnavailable, Message: "远端认证平台地址未配置"}
	}
	prefix, secret, ok := a.RemoteAuthKeyParts()
	if !ok {
		log.Printf("[remote-auth] 远端 API Key 不可用（需完整 prefix.secret）")
		return RemoteAuthResult{Kind: RemoteAuthUnavailable, Message: "远端 API Key 不可用"}
	}
	return remoteAuthLogin(base, prefix, secret, login, password, clientIP, &http.Client{Timeout: remoteAuthTimeout})
}

func remoteAuthLogin(base, prefix, secret, login, password, clientIP string, client *http.Client) RemoteAuthResult {
	bodyBytes, err := json.Marshal(struct {
		Login    string `json:"login"`
		Password string `json:"password"`
	}{Login: login, Password: password})
	if err != nil {
		return RemoteAuthResult{Kind: RemoteAuthUnavailable, Message: "登录请求编码失败"}
	}
	body := string(bodyBytes)
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	nonce, err := RandomToken(16)
	if err != nil {
		return RemoteAuthResult{Kind: RemoteAuthUnavailable, Message: "生成请求随机数失败"}
	}
	req, err := http.NewRequest(http.MethodPost, strings.TrimRight(base, "/")+"/api/v1/auth/login", bytes.NewReader(bodyBytes))
	if err != nil {
		log.Printf("[remote-auth] 创建登录请求失败: %v", err)
		return RemoteAuthResult{Kind: RemoteAuthUnavailable, Message: "远端认证平台地址无效"}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Api-Key", prefix)
	req.Header.Set("X-Signature", "t="+ts+",nonce="+nonce+",v1="+remoteAuthSignature(secret, ts, nonce, body))
	if ip := IPNormalize(clientIP); ip != "" {
		req.Header.Set("X-Forwarded-For", ip)
	}
	resp, err := client.Do(req)
	if err != nil {
		log.Printf("[remote-auth] 请求远端登录失败: %v", err)
		return RemoteAuthResult{Kind: RemoteAuthUnavailable, Message: "远端认证平台暂时不可用"}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		log.Printf("[remote-auth] 读取远端登录响应失败: %v", err)
		return RemoteAuthResult{Kind: RemoteAuthUnavailable, Message: "远端认证平台响应异常"}
	}
	var payload struct {
		OK      bool   `json:"ok"`
		Error   string `json:"error"`
		Message string `json:"message"`
		Data    struct {
			UserID int64  `json:"user_id"`
			Email  string `json:"email"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		log.Printf("[remote-auth] 远端登录响应不是合法 JSON（HTTP %d）", resp.StatusCode)
		return RemoteAuthResult{Kind: RemoteAuthUnavailable, Message: "远端认证平台响应异常"}
	}
	if payload.OK && payload.Data.UserID > 0 && strings.TrimSpace(payload.Data.Email) != "" {
		return RemoteAuthResult{
			Kind: RemoteAuthOK,
			User: RemoteAuthUser{UserID: payload.Data.UserID, Email: strings.ToLower(strings.TrimSpace(payload.Data.Email))},
		}
	}
	msg := strings.TrimSpace(payload.Error)
	if msg == "" {
		msg = strings.TrimSpace(payload.Message)
	}
	kind := classifyRemoteAuthFailure(msg)
	if kind == RemoteAuthUnavailable {
		log.Printf("[remote-auth] 远端登录未通过（HTTP %d）：%s", resp.StatusCode, TruncRunesEllipsis(msg, 120))
	}
	return RemoteAuthResult{Kind: kind, Message: msg}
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
