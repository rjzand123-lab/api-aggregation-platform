// Qwen Code（阿里通义 CLI）反代协议（protocol=qwen-code）。
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	// QwenClientID 官方桌面客户端 client_id（公开的客户端标识，非密钥）
	QwenClientID = "f0304373b74a44d2b584a3fb70ca9e56"
	// QwenScope 申请的权限范围
	QwenScope = "openid profile email model.completion"
	// QwenOAuthBase OAuth 主机
	QwenOAuthBase = "https://chat.qwen.ai"
	// QwenDeviceCodeURL 设备码端点
	QwenDeviceCodeURL = QwenOAuthBase + "/api/v1/oauth2/device/code"
	// QwenTokenURL 换 token / 刷新端点
	QwenTokenURL = QwenOAuthBase + "/api/v1/oauth2/token"
	// QwenDeviceGrant 设备码 grant_type
	QwenDeviceGrant = "urn:ietf:params:oauth:grant-type:device_code"
	// QwenRefreshAheadMs 提前续期阈值：报告要求 token 短效，提前 30s 刷新
	QwenRefreshAheadMs = 30000
	// QwenVerifierTTL 本地 code_verifier 映射保留时长（秒）
	QwenVerifierTTL = 600
	// QwenClientVersion 官方 CLI 版本号（UA 用；上游只要求形如 QwenCode/x.y.z）
	QwenClientVersion = "0.27.0"
	// QwenDefaultBaseURL 缺省推理基址
	QwenDefaultBaseURL = "https://dashscope.aliyuncs.com/compatible-mode/v1"
	// QwenChatPath 对话路径（拼在基址后）
	QwenChatPath = "/chat/completions"
	// qwenRefreshLockTTL 续期并发锁 TTL（秒）
	qwenRefreshLockTTL = 20
)

// QwenDefaultChatURL 缺省完整对话地址（后台「上游完整URL」预填值）
func QwenDefaultChatURL() string { return QwenDefaultBaseURL + QwenChatPath }

// QwenCredential 凭据结构
type QwenCredential struct {
	AccessToken  string
	RefreshToken string
	ExpiresAtMs  int64
	ResourceURL  string
	DeviceCode   string
}

// QwenPKCEPair 生成一对 PKCE 参数（RFC 7636 S256）
func QwenPKCEPair() (verifier, challenge string) {
	b := make([]byte, 32)
	if _, err := randRead(b); err != nil {
		return "", ""
	}
	verifier = base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(verifier))
	challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	return verifier, challenge
}

// qwenBareTokenOK 裸 token 长度/字符形状（避免把任意文本当 token 发给上游）
func qwenBareTokenOK(s string) bool {
	if len(s) < 16 || len(s) > 4096 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' ||
			c == '.' || c == '_' || c == '~' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}

// QwenParseCredential 解析明文凭据；也接受裸 access token（此时无法自动续期）。
func QwenParseCredential(plain string) *QwenCredential {
	plain = strings.TrimSpace(plain)
	if plain == "" || len(plain) > 8192 {
		return nil
	}
	if plain[0] != '{' {
		if !qwenBareTokenOK(plain) {
			return nil
		}
		return &QwenCredential{AccessToken: plain}
	}
	var j map[string]any
	if err := json.Unmarshal([]byte(plain), &j); err != nil || j == nil {
		return nil
	}
	token := strings.TrimSpace(firstNonEmptyStr(j, "accessToken", "access_token"))
	if token == "" || len(token) > 4096 {
		return nil
	}
	return &QwenCredential{
		AccessToken:  token,
		RefreshToken: strings.TrimSpace(firstNonEmptyStr(j, "refreshToken", "refresh_token")),
		ExpiresAtMs:  int64(firstInt(j, "expiresAtMs", "expiry_date")),
		ResourceURL:  strings.TrimSpace(firstNonEmptyStr(j, "resourceUrl", "resource_url")),
		DeviceCode:   strings.TrimSpace(strOf(j, "deviceCode")),
	}
}

// QwenSerializeCredential 序列化凭据（写库 / 返回管理员；空字段不落库）
func QwenSerializeCredential(c *QwenCredential) string {
	out := map[string]any{
		"accessToken":  c.AccessToken,
		"refreshToken": c.RefreshToken,
		"expiresAtMs":  c.ExpiresAtMs,
	}
	if c.ResourceURL != "" {
		out["resourceUrl"] = c.ResourceURL
	}
	if c.DeviceCode != "" {
		out["deviceCode"] = c.DeviceCode
	}
	b, err := json.Marshal(out)
	if err != nil {
		return ""
	}
	return string(b)
}

// qwenTokenExpiry 解析上游 expires_in / expires_at 为毫秒时间戳；无法判定时返回 0。
//
// 官方 CLI 用 expires_in（秒）→ expiry_date = now + expires_in*1000。
func qwenTokenExpiry(doc map[string]any) int64 {
	if in, ok := doc["expires_in"]; ok && in != nil {
		if f, ok := toFloat(in); ok && f > 0 {
			return time.Now().Unix()*1000 + int64(f*1000)
		}
	}
	if at, ok := doc["expires_at"]; ok && at != nil {
		if f, ok := toFloat(at); ok {
			if f < 1e12 {
				return int64(f * 1000)
			}
			return int64(f)
		}
	}
	return 0
}

// QwenNeedsRefresh 距过期不足阈值时判定需要续期（有效期未知返回 false）
func QwenNeedsRefresh(c *QwenCredential) bool {
	if c == nil || c.ExpiresAtMs <= 0 {
		return false // 有效期未知：交给上游 401 后由管理员重新登录，不盲目刷新
	}
	return c.ExpiresAtMs-nowMs() < QwenRefreshAheadMs
}

// ---- 合并自 qwencode_part2.go ----

// 本文件由 qwencode.go 按职责拆分而来（原文件超 200 行硬上限）。

// qwenHTTPForm 发一次表单请求（官方 OAuth 端点只认表单，不认 JSON）
func (a *App) qwenHTTPForm(endpoint string, form map[string]string) (int, string, error) {
	var sb strings.Builder
	first := true
	for _, k := range sortedKeys(form) {
		if !first {
			sb.WriteByte('&')
		}
		first = false
		sb.WriteString(url.QueryEscape(k))
		sb.WriteByte('=')
		sb.WriteString(url.QueryEscape(form[k]))
	}
	up := &UpstreamRequest{
		URL: endpoint,
		Headers: []HeaderKV{
			{"Content-Type", "application/x-www-form-urlencoded"},
			{"Accept", "application/json"},
			// 与官方 CLI 同款身份；上游对空 UA 更易触发风控
			{"User-Agent", "QwenCode/" + QwenClientVersion + " (linux; x64)"},
		},
		Payload: []byte(sb.String()),
	}
	res := a.forwardRaw(up, 20*time.Second)
	if res.Err != nil {
		return 0, "", res.Err
	}
	return res.HTTP, string(res.Body), nil
}

// qwenCredentialFromToken token 端点响应 → 凭据结构（保留旧 refreshToken / resourceUrl）
func qwenCredentialFromToken(doc map[string]any, old *QwenCredential) *QwenCredential {
	c := &QwenCredential{
		AccessToken:  strOf(doc, "access_token"),
		RefreshToken: strOf(doc, "refresh_token"),
		ExpiresAtMs:  qwenTokenExpiry(doc),
		ResourceURL:  strings.TrimSpace(strOf(doc, "resource_url")),
	}
	if old != nil {
		if c.RefreshToken == "" {
			c.RefreshToken = old.RefreshToken
		}
		if c.ResourceURL == "" {
			c.ResourceURL = old.ResourceURL
		}
	}
	if c.ExpiresAtMs <= 0 {
		// 上游没给就保守按 1h
		c.ExpiresAtMs = nowMs() + 3600000
	}
	return c
}

// qwenRefreshToken 用 refresh_token 换新 token；失败返回 nil
// （调用方继续用旧 token，由上游 401 暴露）
func (a *App) qwenRefreshToken(c *QwenCredential) *QwenCredential {
	if c == nil || strings.TrimSpace(c.RefreshToken) == "" {
		return nil
	}
	httpCode, body, err := a.qwenHTTPForm(QwenTokenURL, map[string]string{
		"grant_type":    "refresh_token",
		"refresh_token": c.RefreshToken,
		"client_id":     QwenClientID,
	})
	if err != nil || httpCode < 200 || httpCode >= 300 {
		return nil
	}
	var j map[string]any
	if json.Unmarshal([]byte(body), &j) != nil || j == nil {
		return nil
	}
	if strOf(j, "access_token") == "" {
		return nil
	}
	return qwenCredentialFromToken(j, c)
}

// qwenRefreshAndPersist 续期并密文回写 source_keys（Redis 短锁防并发轮换）
func (a *App) qwenRefreshAndPersist(c *QwenCredential, sourceKeyID int) *QwenCredential {
	if sourceKeyID <= 0 {
		return a.qwenRefreshToken(c)
	}
	lockKey := "qwen_refresh_lock:" + strconv.Itoa(sourceKeyID)
	locked, err := a.Redis.SetNX(lockKey, "1")
	if err != nil || !locked {
		// 其它进程正在续期，本次沿用手上 token
		return nil
	}
	a.Redis.Expire(lockKey, qwenRefreshLockTTL)
	defer a.Redis.Del(lockKey)

	fresh := a.qwenRefreshToken(c)
	if fresh == nil {
		return nil
	}
	if enc, eerr := a.KeyEncrypt(QwenSerializeCredential(fresh)); eerr == nil {
		a.DB.Exec("UPDATE source_keys SET key_value = ? WHERE id = ?", enc, sourceKeyID)
	}
	return fresh
}

// QwenResolveCredential 取本次请求可用凭据（必要时先续期）；解析失败返回 nil
func (a *App) QwenResolveCredential(plainKey string, sourceKeyID int) *QwenCredential {
	c := QwenParseCredential(plainKey)
	if c == nil {
		return nil
	}
	if !QwenNeedsRefresh(c) {
		return c
	}
	// 没有 refresh_token 时无法续期，直接把旧 token 交给上游（401 会明确暴露）
	if strings.TrimSpace(c.RefreshToken) == "" {
		return c
	}
	if fresh := a.qwenRefreshAndPersist(c, sourceKeyID); fresh != nil {
		return fresh
	}
	return c
}

// qwenUserAgent 官方 CLI 身份 UA（上游按它识别客户端；缺了会更容易被限流/风控）
func qwenUserAgent() string {
	return "QwenCode/" + QwenClientVersion + " (linux; x64)"
}

// qwenEndpoint 凭据 → 推理地址
//
// 优先用后台配置的 base_url（完整含 /chat/completions），
// 未配置时按官方规则用 resourceUrl + /v1（缺省 dashscope）。
func qwenEndpoint(src map[string]any, c *QwenCredential) string {
	base := strings.TrimRight(strings.TrimSpace(strOf(src, "base_url")), "/")
	if base != "" {
		return base
	}
	resource := strings.TrimRight(strings.TrimSpace(c.ResourceURL), "/")
	if resource != "" {
		if !strings.HasPrefix(resource, "http://") && !strings.HasPrefix(resource, "https://") {
			resource = "https://" + resource
		}
		if strings.HasSuffix(resource, "/v1") {
			base = resource
		} else {
			base = resource + "/v1"
		}
		return base + QwenChatPath
	}
	return QwenDefaultChatURL()
}

// ---- 合并自 qwencode_part3.go ----

// 本文件由 qwencode.go 按职责拆分而来（原文件超 200 行硬上限）。

// qwenUpstreamHeaders 上游请求头（不含源自定义头）
func qwenUpstreamHeaders(c *QwenCredential, stream bool) []HeaderKV {
	accept := "application/json"
	if stream {
		accept = "text/event-stream"
	}
	ua := qwenUserAgent()
	return []HeaderKV{
		{"Authorization", "Bearer " + c.AccessToken},
		{"Content-Type", "application/json"},
		{"Accept", accept},
		{"Cache-Control", "no-cache"},
		{"Accept-Encoding", "identity"},
		{"User-Agent", ua},
		{"X-DashScope-CacheControl", "enable"},
		{"X-DashScope-UserAgent", ua},
		{"X-DashScope-AuthType", "qwen-oauth"},
	}
}

// qwenPrepareBody 请求体透传：只按调用方语义对齐 stream 标记，
// 其余字段（tools/temperature/…）原样保留。
func qwenPrepareBody(body map[string]any, stream bool) map[string]any {
	if stream {
		body["stream"] = true
	} else if _, ok := body["stream"]; ok {
		body["stream"] = false
	}
	return body
}

// QwenBuildRequest 构造 Qwen Code 对话请求
func QwenBuildRequest(src map[string]any, c *QwenCredential, body map[string]any, stream bool) (*UpstreamRequest, error) {
	if c == nil || strings.TrimSpace(c.AccessToken) == "" {
		return nil, fmt.Errorf("Qwen Code 渠道凭据不可用：缺少 accessToken，请重新做设备码登录")
	}
	if strings.TrimSpace(strOf(body, "model")) == "" {
		return nil, fmt.Errorf("缺少模型名")
	}
	raw, err := encodeJSON(qwenPrepareBody(copyMap(body), stream))
	if err != nil {
		return nil, err
	}
	headers := qwenUpstreamHeaders(c, stream)
	headers = mergeExtraHeaders(headers, strOf(src, "extra_headers"))
	return &UpstreamRequest{URL: qwenEndpoint(src, c), Headers: headers, Payload: raw}, nil
}

// QwenProbeModels 「从 API 获取模型」入口
//
// Qwen Code 的 OAuth 凭据上游没有官方 /models 目录接口，但后台允许配置
// OpenAI 兼容的 base_url：那种上游通常有 /models。因此先真去问一次，
// 拿到就用真实目录；拿不到如实报错，绝不内置假名单。
func (a *App) QwenProbeModels(src map[string]any, key string, keyID int) IFlowProbeResult {
	base := strings.TrimRight(strings.TrimSpace(strOf(src, "base_url")), "/")
	if base == "" {
		base = QwenDefaultChatURL()
	}
	c := a.QwenResolveCredential(key, keyID)
	if c == nil || c.AccessToken == "" {
		return IFlowProbeResult{URL: base, Error: "凭据无法解析（缺少 accessToken），请重新做设备码登录"}
	}
	modelsURL := base + "/models"
	if r, ok := a.qwenRemoteModels(modelsURL, c); ok {
		return r
	}
	return IFlowProbeResult{URL: modelsURL, Count: 0,
		Error: "上游没有返回模型目录（" + modelsURL + "）；请在上方手动填写可用模型名"}
}

// qwenRemoteModels 试问上游 /models（OpenAI 兼容形状：data[].id）
//
// 只有 2xx 且能解析出非空 data[] 才算成功；其余（404/401/形状不符）一律返回
// ok=false，由调用方如实报错——不拿内置表冒充。
func (a *App) qwenRemoteModels(modelsURL string, c *QwenCredential) (IFlowProbeResult, bool) {
	res := a.probeHTTP("GET", modelsURL, []HeaderKV{
		{"Authorization", "Bearer " + c.AccessToken},
		{"Accept", "application/json"},
		{"User-Agent", "QwenCode/" + QwenClientVersion},
	}, nil, 15*time.Second)
	if res.Err != nil || res.HTTP < 200 || res.HTTP >= 300 {
		return IFlowProbeResult{}, false
	}
	var j map[string]any
	if json.Unmarshal(res.Body, &j) != nil || j == nil {
		return IFlowProbeResult{}, false
	}
	data, _ := j["data"].([]any)
	models := make([]map[string]any, 0, len(data))
	for _, raw := range data {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		id := strings.TrimSpace(strOf(m, "id"))
		if id == "" {
			continue
		}
		models = append(models, map[string]any{"id": id, "name": id})
	}
	if len(models) == 0 {
		return IFlowProbeResult{}, false
	}
	return IFlowProbeResult{OK: true, Models: models, URL: modelsURL, Count: len(models), Source: "upstream"}, true
}

// ---------------------------------------------------------------- 设备码登录

// qwenVerifierKey settings 键：device_code 只出现在哈希里，不落明文键名。
// 必须用 sha1（与 PHP 一致）：skey 是 varchar(64)，sha256 加前缀会超长被截断；
// 用 sha1 还保证 PHP↔Go 切换时未过期的一次性 verifier 仍能复用。
func qwenVerifierKey(deviceCode string) string {
	sum := sha1.Sum([]byte(deviceCode))
	return "qwen_dev_" + hex.EncodeToString(sum[:])
}

// qwenSaveVerifier 暂存 code_verifier（10 分钟）
//
// 写失败必须让调用方知道：verifier 存不进去，后面的轮询就必然报「设备码已过期」，
// 管理员会以为是自己没及时授权，实际是写库失败。
func (a *App) qwenSaveVerifier(deviceCode, verifier string) error {
	err := a.SettingPut(qwenVerifierKey(deviceCode),
		fmt.Sprintf(`{"v":%q,"e":%d}`, verifier, time.Now().Unix()+QwenVerifierTTL))
	a.qwenPruneVerifiers()
	return err
}

// qwenPruneVerifiers 清理过期的 verifier 映射（只扫本前缀，最多 200 行）
func (a *App) qwenPruneVerifiers() {
	rows, err := a.DB.Query("SELECT skey, svalue FROM settings WHERE LEFT(skey, 9) = 'qwen_dev_' LIMIT 200")
	if err != nil {
		return
	}
	now := time.Now().Unix()
	for _, row := range rows {
		var j struct {
			V string `json:"v"`
			E int64  `json:"e"`
		}
		ok := json.Unmarshal([]byte(strOf(row, "svalue")), &j) == nil
		if !ok || j.E < now {
			a.DB.Exec("DELETE FROM settings WHERE skey = ?", strOf(row, "skey"))
		}
	}
}

// qwenTakeVerifier 取出 code_verifier；不存在/已过期返回空串（轮询是重复动作，不删除）
func (a *App) qwenTakeVerifier(deviceCode string) string {
	raw := a.SettingGet(qwenVerifierKey(deviceCode), "")
	var j struct {
		V string `json:"v"`
		E int64  `json:"e"`
	}
	if json.Unmarshal([]byte(raw), &j) != nil || j.E < time.Now().Unix() {
		return ""
	}
	return j.V
}

// qwenForgetVerifier 删除映射（授权成功 / 设备码作废后）
func (a *App) qwenForgetVerifier(deviceCode string) {
	a.DB.Exec("DELETE FROM settings WHERE skey = ?", qwenVerifierKey(deviceCode))
}

// ---- 合并自 qwencode_part4.go ----

// 本文件由 qwencode.go 按职责拆分而来（原文件超 200 行硬上限）。

// QwenDeviceStart 发起设备码登录
func (a *App) QwenDeviceStart() (map[string]any, string) {
	verifier, challenge := QwenPKCEPair()
	if verifier == "" {
		return nil, "生成 PKCE 参数失败"
	}
	httpCode, body, err := a.qwenHTTPForm(QwenDeviceCodeURL, map[string]string{
		"client_id":             QwenClientID,
		"scope":                 QwenScope,
		"code_challenge":        challenge,
		"code_challenge_method": "S256",
	})
	if err != nil {
		return nil, "连不上 Qwen 授权服务器：" + err.Error()
	}
	var j map[string]any
	if json.Unmarshal([]byte(body), &j) != nil || j == nil {
		// 阿里云 WAF 对陌生 IP 会返回 HTML 拦截页（405），此时不是协议错误
		return nil, "上游返回非 JSON（HTTP " + strconv.Itoa(httpCode) +
			"，可能被 Qwen 风控拦截，请稍后重试或改用代理）"
	}
	dc := strings.TrimSpace(strOf(j, "device_code"))
	uc := strings.TrimSpace(strOf(j, "user_code"))
	vu := strings.TrimSpace(firstNonEmptyStr(j, "verification_uri", "verification_url"))
	if dc == "" || uc == "" || vu == "" {
		errMsg := strings.TrimSpace(strOf(j, "error"))
		if errMsg != "" {
			errMsg = "（" + errMsg + "）"
		}
		return nil, "设备码响应缺少必需字段" + errMsg
	}
	if err := a.qwenSaveVerifier(dc, verifier); err != nil {
		return nil, "设备码已申请成功，但暂存 PKCE 校验串失败（settings 表写入异常），请重试"
	}
	expiresIn := firstInt(j, "expires_in")
	if expiresIn <= 0 {
		expiresIn = 900
	}
	interval := firstInt(j, "interval")
	if interval <= 0 {
		interval = 5
	}
	return map[string]any{
		"verification_url":          vu,
		"verification_uri_complete": strings.TrimSpace(strOf(j, "verification_uri_complete")),
		"user_code":                 uc,
		"device_code":               dc,
		"expires_in":                expiresIn,
		"interval":                  interval,
	}, ""
}

// QwenDevicePoll 轮询一次授权结果
//
// 返回 map 的 status 字段：ok / pending / error
func (a *App) QwenDevicePoll(deviceCode string) map[string]any {
	verifier := a.qwenTakeVerifier(deviceCode)
	if verifier == "" {
		return map[string]any{"status": "error", "error": "设备码已过期或不存在，请重新发起登录"}
	}
	httpCode, body, err := a.qwenHTTPForm(QwenTokenURL, map[string]string{
		"grant_type":    QwenDeviceGrant,
		"client_id":     QwenClientID,
		"device_code":   deviceCode,
		"code_verifier": verifier,
	})
	if err != nil {
		return map[string]any{"status": "error", "error": "连不上 Qwen 授权服务器：" + err.Error()}
	}
	var j map[string]any
	if json.Unmarshal([]byte(body), &j) != nil || j == nil {
		return map[string]any{"status": "error", "error": "上游返回非 JSON（HTTP " +
			strconv.Itoa(httpCode) + "，可能被 Qwen 风控拦截，请稍后重试或改用代理）"}
	}
	token := strings.TrimSpace(strOf(j, "access_token"))
	if httpCode >= 200 && httpCode < 300 && token != "" {
		a.qwenForgetVerifier(deviceCode)
		c := qwenCredentialFromToken(j, nil)
		return map[string]any{"status": "ok", "credential": c}
	}
	switch strOf(j, "error") {
	case "authorization_pending":
		return map[string]any{"status": "pending"}
	case "slow_down":
		return map[string]any{"status": "pending", "slow_down": true}
	case "expired_token":
		a.qwenForgetVerifier(deviceCode)
		return map[string]any{"status": "error", "error": "设备码已过期，请重新发起登录"}
	case "access_denied":
		a.qwenForgetVerifier(deviceCode)
		return map[string]any{"status": "error", "error": "管理员在授权页拒绝了本次登录"}
	}
	errName := strOf(j, "error")
	desc := strings.Join(strings.Fields(strOf(j, "error_description")), " ")
	desc = TruncRunes(desc, 160)
	msg := "授权失败（HTTP " + strconv.Itoa(httpCode)
	if errName != "" {
		msg += "，" + errName
	}
	if desc != "" {
		msg += "：" + desc
	}
	msg += "）"
	return map[string]any{"status": "error", "error": msg}
}
