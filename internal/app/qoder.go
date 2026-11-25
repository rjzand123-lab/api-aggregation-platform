// Qoder 凭据生命周期与请求构造（protocol=qoder 专用）。
//
// OpenAPI 平面（实测 2026-11-09）：
//
//	POST /api/v1/jobToken/exchange   {"personal_token":"pt-..."}
//	POST /api/v1/jobToken/refresh    {"refresh_token":"jrt-..."}
//	GET  /api/v1/userinfo            Authorization: Bearer <jt/jrt>
//
// 推理平面见 qoder_sign.go（COSY 签名 + Encode=1）。
//
// 对齐 PHP common/qoder-token.php + qoder-upstream.php + qoder-catalog.php
// + qoder-stream.php。
package app

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

// qoderOpenAPIHeaders OpenAPI 平面公共头（PAT 交换 / 刷新）
func qoderOpenAPIHeaders() []HeaderKV {
	return []HeaderKV{
		{"Content-Type", "application/json"},
		{"Accept", "application/json"},
		{"User-Agent", "qoder-connect"},
		{"Cosy-Version", QoderOpenAPIVersion},
		{"Cosy-ClientType", QoderOpenAPIClientType},
	}
}

// qoderHTTP 发一次 OpenAPI 请求（不抛异常）
func (a *App) qoderHTTP(endpoint string, headers []HeaderKV, body string, method string) (int, string, error) {
	var payload []byte
	if method == "POST" {
		payload = []byte(body)
	}
	res := a.probeHTTP(method, endpoint, headers, payload, 20*time.Second)
	if res.Err != nil {
		return 0, "", res.Err
	}
	return res.HTTP, string(res.Body), nil
}

// qoderFetchUID userinfo：普通 Bearer 即可（COSY 签名需要 uid，而这一步就是为了拿 uid）
func (a *App) qoderFetchUID(token string) string {
	httpCode, body, err := a.qoderHTTP(QoderOpenAPI+"/api/v1/userinfo", []HeaderKV{
		{"Authorization", "Bearer " + token},
		{"Accept", "application/json"},
		{"User-Agent", "qoder-connect"},
	}, "", "GET")
	if err != nil || httpCode < 200 || httpCode >= 300 {
		return ""
	}
	var j map[string]any
	if json.Unmarshal([]byte(body), &j) != nil || j == nil {
		return ""
	}
	return strings.TrimSpace(strOf(j, "id"))
}

// QoderExchangeResult PAT 交换结果
type QoderExchangeResult struct {
	OK         bool
	Error      string
	Credential *QoderCredential
}

// QoderExchangePAT PAT → jobToken 交换，并补齐 uid / machineId
func (a *App) QoderExchangePAT(pat string) QoderExchangeResult {
	pat = strings.TrimSpace(pat)
	if !qoderValidatePAT(pat) {
		return QoderExchangeResult{Error: "PAT 格式不正确：应为 pt- 开头的令牌"}
	}
	reqBody, _ := json.Marshal(map[string]any{"personal_token": pat})
	httpCode, body, err := a.qoderHTTP(QoderOpenAPI+"/api/v1/jobToken/exchange", qoderOpenAPIHeaders(), string(reqBody), "POST")
	if err != nil {
		return QoderExchangeResult{Error: "连不上 Qoder OpenAPI，请检查服务器网络"}
	}
	if httpCode == 401 || httpCode == 403 {
		return QoderExchangeResult{Error: "PAT 被拒绝（可能已吊销或填错）"}
	}
	if httpCode < 200 || httpCode >= 300 {
		return QoderExchangeResult{Error: "PAT 交换失败（上游 HTTP " + strconv.Itoa(httpCode) + "）"}
	}
	var j map[string]any
	if json.Unmarshal([]byte(body), &j) != nil || j == nil {
		return QoderExchangeResult{Error: "PAT 交换没有返回 token（PAT 可能无效）"}
	}
	token := strings.TrimSpace(strOf(j, "token"))
	if token == "" {
		return QoderExchangeResult{Error: "PAT 交换没有返回 token（PAT 可能无效）"}
	}
	uid := a.qoderFetchUID(token)
	if uid == "" {
		return QoderExchangeResult{Error: "无法读取 Qoder 账号信息（uid），PAT 可能已失效"}
	}
	return QoderExchangeResult{OK: true, Credential: &QoderCredential{
		Token:        token,
		RefreshToken: strings.TrimSpace(strOf(j, "refresh_token")),
		UID:          uid,
		MachineID:    QoderUUID4(),
		ExpiresAtMs:  qoderTokenExpiry(j),
		PAT:          pat,
	}}
}

// qoderRefreshToken 用 refresh_token 换新 token；失败返回 nil
func (a *App) qoderRefreshToken(c *QoderCredential) *QoderCredential {
	rt := strings.TrimSpace(c.RefreshToken)
	if rt == "" {
		return nil
	}
	reqBody, _ := json.Marshal(map[string]any{"refresh_token": rt})
	httpCode, body, err := a.qoderHTTP(QoderOpenAPI+"/api/v1/jobToken/refresh", qoderOpenAPIHeaders(), string(reqBody), "POST")
	if err != nil || httpCode < 200 || httpCode >= 300 {
		return nil
	}
	var j map[string]any
	if json.Unmarshal([]byte(body), &j) != nil || j == nil {
		return nil
	}
	token := strings.TrimSpace(strOf(j, "token"))
	if token == "" {
		return nil
	}
	rt2 := firstNonEmptyStr(j, "refreshToken", "refresh_token")
	if rt2 == "" {
		rt2 = rt
	}
	return &QoderCredential{
		Token:        token,
		RefreshToken: rt2,
		UID:          c.UID,
		MachineID:    c.MachineID,
		ExpiresAtMs:  qoderTokenExpiry(j),
		PAT:          c.PAT,
	}
}

// qoderRefreshAndPersist 续期并回写（Redis 短锁防并发轮换失效）
//
// 续期失败回落 PAT 重换。
func (a *App) qoderRefreshAndPersist(c *QoderCredential, sourceKeyID int) *QoderCredential {
	if sourceKeyID <= 0 {
		return a.qoderRefreshToken(c)
	}
	lockKey := "qoder_refresh_lock:" + strconv.Itoa(sourceKeyID)
	locked, err := a.Redis.SetNX(lockKey, "1")
	if err != nil || !locked {
		return nil // 其它进程正在续期，本次用原 token
	}
	a.Redis.Expire(lockKey, qoderRefreshLockTTL)
	defer a.Redis.Del(lockKey)

	fresh := a.qoderRefreshToken(c)
	if fresh == nil && c.PAT != "" {
		if ex := a.QoderExchangePAT(c.PAT); ex.OK {
			fresh = ex.Credential
		}
	}
	if fresh == nil {
		return nil
	}
	if fresh.ExpiresAtMs <= 0 {
		fresh.ExpiresAtMs = nowMs() + 3600000
	}
	if enc, eerr := a.KeyEncrypt(QoderSerializeCredential(fresh)); eerr == nil {
		a.DB.Exec("UPDATE source_keys SET key_value = ? WHERE id = ?", enc, sourceKeyID)
	}
	return fresh
}
