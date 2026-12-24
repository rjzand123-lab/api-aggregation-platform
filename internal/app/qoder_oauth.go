// Qoder 网页授权（2026-12-23）：对齐 dsh-provider-qoder 的 PKCE device flow。
// 流程：begin 生成 verifier/challenge/nonce → 浏览器在 qoder 官网选账号 →
// poll 用 /api/v1/deviceToken/poll 取 token → userinfo 补 uid → 生成凭据。
package app

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
)

// qoderOAuthClientID 官方网页授权的公开 client_id（非机密）
const qoderOAuthClientID = "e883ade2-e6e3-4d6d-adf7-f92ceff5fdcb"

// qoderOAuthState 发起授权时暂存的 verifier/nonce（Redis，10 分钟）
type qoderOAuthState struct {
	Verifier string `json:"verifier"`
	Nonce    string `json:"nonce"`
	Region   string `json:"region"`
}

// QoderOAuthBegin 生成授权链接与 state（返回给面板展示）
func (a *App) QoderOAuthBegin(region string) (authURL, state string, err error) {
	reg := NormalizeQoderRegion(region)
	verifier := qoderRandomToken(48)
	challenge := qoderPKCEChallenge(verifier)
	nonce := QoderUUID4()
	state = QoderUUID4()
	st := qoderOAuthState{Verifier: verifier, Nonce: nonce, Region: reg}
	b, _ := json.Marshal(st)
	if err := a.Redis.SetEX("qoder_oauth:"+state, 600, string(b)); err != nil {
		return "", "", errors.New("无法保存授权会话，请稍后重试")
	}
	q := url.Values{}
	q.Set("challenge", challenge)
	q.Set("challenge_method", "S256")
	q.Set("nonce", nonce)
	q.Set("machine_id", QoderUUID4())
	q.Set("client_id", qoderOAuthClientID)
	host := "https://qoder.com.cn"
	if reg == QoderRegionGlobal {
		host = "https://qoder.com"
	}
	return host + "/device/selectAccounts?" + q.Encode(), state, nil
}

// QoderOAuthPoll 查询授权结果：返回凭据（成功），pending=true 表示还在等用户授权
func (a *App) QoderOAuthPoll(state string) (cred *QoderCredential, pending bool, errMsg string) {
	state = strings.TrimSpace(state)
	if state == "" {
		return nil, false, "缺少授权会话标识（state）"
	}
	raw, err := a.Redis.Get("qoder_oauth:" + state)
	if err != nil || raw == "" {
		return nil, false, "授权会话已过期，请重新发起"
	}
	var st qoderOAuthState
	if json.Unmarshal([]byte(raw), &st) != nil {
		return nil, false, "授权会话数据损坏，请重新发起"
	}
	reg := NormalizeQoderRegion(st.Region)
	q := url.Values{}
	q.Set("nonce", st.Nonce)
	q.Set("verifier", st.Verifier)
	q.Set("challenge_method", "S256")
	endpoint := qoderOpenAPIBase(reg) + "/api/v1/deviceToken/poll?" + q.Encode()
	httpCode, body, err := a.qoderHTTP(endpoint, qoderOpenAPIHeaders(), "", "GET")
	if err != nil {
		return nil, true, ""
	}
	if httpCode == 404 || httpCode == 429 || httpCode >= 500 {
		return nil, true, ""
	}
	if httpCode == 401 || httpCode == 403 {
		return nil, false, "网页授权被拒绝或已取消"
	}
	if httpCode < 200 || httpCode >= 300 {
		return nil, false, "授权轮询失败（上游 HTTP " + strconv.Itoa(httpCode) + "）"
	}
	var j map[string]any
	if json.Unmarshal([]byte(body), &j) != nil || j == nil {
		return nil, false, "授权返回不是合法 JSON"
	}
	token := strings.TrimSpace(firstNonEmptyStr(j, "device_token", "token"))
	if token == "" {
		return nil, false, "授权返回缺少 token"
	}
	a.Redis.Del("qoder_oauth:" + state)
	uid := a.qoderFetchUID(token, reg)
	return &QoderCredential{
		Token:        token,
		RefreshToken: strings.TrimSpace(strOf(j, "refresh_token")),
		UID:          uid,
		MachineID:    QoderUUID4(),
		ExpiresAtMs:  qoderTokenExpiry(j),
		Region:       reg,
	}, false, ""
}

// qoderRandomToken base64url 随机串（PKCE verifier）
func qoderRandomToken(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return QoderUUID4()
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// qoderPKCEChallenge S256 challenge
func qoderPKCEChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}
