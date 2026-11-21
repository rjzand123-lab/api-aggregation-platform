// Gemini CLI（Google Code Assist）反代协议（protocol=gemini-cli）。
//
// 上游是 Code Assist 私有 JSON，不是 OpenAI / Gemini 公开协议：
//
//	POST {CODE_ASSIST}/v1internal:generateContent             （非流式）
//	POST {CODE_ASSIST}/v1internal:streamGenerateContent?alt=sse（流式）
//	body {model, project, request:{contents, systemInstruction?, generationConfig?, tools?}}
//
// 响应统一包在 `response` 字段里。
//
// 对齐 PHP common/geminicli-{auth,token,project,upstream,messages,tools,response,stream,catalog}.php。
//
// 凭据是桌面端 ~/.gemini/oauth_creds.json（OAuth 回环回调在用户桌面，
// 服务端只能粘贴），项目号由 loadCodeAssist 自动发现并缓存。
//
// ⚠ client_secret 是 Google 认定的密钥形态（GitHub push protection 会拒推），
// 必须从 config 读取，不写死在源码里。缺这段时该渠道不可用（refresh 时给明确提示）。
package app

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	// GeminiOAuthTokenURL 刷新端点
	GeminiOAuthTokenURL = "https://oauth2.googleapis.com/token"
	// GeminiOAuthClientID Gemini CLI desktop OAuth 客户端（公开常量）
	GeminiOAuthClientID = "681255809395-oo8ft2oprdrnp9e3aqf6av3hmdib135j.apps.googleusercontent.com"
	// GeminiOAuthScope 官方 CLI 申请的 scope
	GeminiOAuthScope = "https://www.googleapis.com/auth/cloud-platform https://www.googleapis.com/auth/userinfo.email"
	// GeminiCodeAssist Code Assist 平面（项目发现与推理同源）
	GeminiCodeAssist = "https://cloudcode-pa.googleapis.com"
	// GeminiAPIVersion Code Assist 私有 API 版本（不是公开的 v1beta）
	GeminiAPIVersion = "v1internal"
	// GeminiCLIVersion 伪装 CLI 版本（上游按此识别客户端）
	GeminiCLIVersion = "0.31.0"
	// GeminiAPIClient 伪装 SDK 标识
	GeminiAPIClient = "google-genai-sdk/1.41.0 gl-node/v22.19.0"
	// GeminiRefreshAheadMs access_token 提前续期阈值（Google 默认有效期 1h）
	GeminiRefreshAheadMs = 300000
	// GeminiRefreshLockTTL 续期并发锁 TTL（秒）
	GeminiRefreshLockTTL = 20
	// GeminiProjectTTL 项目缓存 TTL（秒）
	GeminiProjectTTL = 3600
)

// GeminiCredential Gemini CLI 凭据（与桌面端 oauth_creds.json 形状一致）
type GeminiCredential struct {
	AccessToken  string
	RefreshToken string
	ExpiresAtMs  int64
	Scope        string
	TokenType    string
	ProjectID    string
}

// GeminiOAuthClientSecret 从 config 读取 client_secret
//
// 不写进源码：这是 Google 认定的密钥形态，GitHub push protection 会直接拒绝推送。
// 新部署环境缺这段时该渠道不可用（会在 refresh 时给出明确中文提示），不影响其他渠道。
func (a *App) GeminiOAuthClientSecret() string {
	return strings.TrimSpace(a.Cfg.GeminiCLI.ClientSecret)
}

// GeminiParseCredential 解析明文凭据；形状不符返回 nil
func GeminiParseCredential(plain string) *GeminiCredential {
	plain = strings.TrimSpace(plain)
	if plain == "" || len(plain) > 16384 || plain[0] != '{' {
		return nil
	}
	var j map[string]any
	if err := json.Unmarshal([]byte(plain), &j); err != nil || j == nil {
		return nil
	}
	access := strings.TrimSpace(firstNonEmptyStr(j, "access_token", "accessToken"))
	refresh := strings.TrimSpace(firstNonEmptyStr(j, "refresh_token", "refreshToken"))
	if access == "" && refresh == "" {
		return nil
	}
	c := &GeminiCredential{
		AccessToken:  access,
		RefreshToken: refresh,
		ExpiresAtMs:  int64(firstInt(j, "expiry_date", "expiresAtMs")),
		Scope:        strings.TrimSpace(strOf(j, "scope")),
		TokenType:    strings.TrimSpace(strOf(j, "token_type")),
		ProjectID:    strings.TrimSpace(firstNonEmptyStr(j, "project_id", "cloudaicompanionProject")),
	}
	if c.Scope == "" {
		c.Scope = GeminiOAuthScope
	}
	if c.TokenType == "" {
		c.TokenType = "Bearer"
	}
	return c
}

// GeminiSerializeCredential 序列化凭据（写库 / 返回管理员），保持 raw oauth_creds.json 形状
func GeminiSerializeCredential(c *GeminiCredential) string {
	scope := c.Scope
	if scope == "" {
		scope = GeminiOAuthScope
	}
	tokenType := c.TokenType
	if tokenType == "" {
		tokenType = "Bearer"
	}
	out := map[string]any{
		"access_token":  c.AccessToken,
		"refresh_token": c.RefreshToken,
		"expiry_date":   c.ExpiresAtMs,
		"scope":         scope,
		"token_type":    tokenType,
	}
	if c.ProjectID != "" {
		out["project_id"] = c.ProjectID
	}
	b, err := json.Marshal(out)
	if err != nil {
		return ""
	}
	return string(b)
}

// GeminiNeedsRefresh 距过期不足阈值即需续期；有效期未知时不盲目刷新
func GeminiNeedsRefresh(c *GeminiCredential) bool {
	if c == nil || c.ExpiresAtMs <= 0 {
		return false
	}
	return c.ExpiresAtMs-nowMs() < GeminiRefreshAheadMs
}

// GeminiTokenPrefix 只留前 6 位（日志/错误/回显一律用它，禁止输出完整 token）
func GeminiTokenPrefix(token string) string {
	if token == "" {
		return ""
	}
	if len(token) <= 6 {
		return token + "…"
	}
	return token[:6] + "…"
}

// GeminiMask 把已知敏感串从文本里抹掉（上游错误体会回显 token 片段）
func GeminiMask(text string, secrets []string) string {
	for _, s := range secrets {
		if len(s) > 6 {
			text = strings.ReplaceAll(text, s, s[:6]+"…")
		}
	}
	return text
}

// geminiHTTP 通用 JSON/表单请求
func (a *App) geminiHTTP(endpoint string, headers []HeaderKV, body string, method string) (int, string, error) {
	up := &UpstreamRequest{URL: endpoint, Headers: headers}
	if method == "" {
		method = "POST"
	}
	if method == "POST" {
		up.Payload = []byte(body)
	}
	res := a.probeHTTP(method, endpoint, headers, up.Payload, 25*time.Second)
	if res.Err != nil {
		return 0, "", res.Err
	}
	return res.HTTP, string(res.Body), nil
}

// geminiCredentialFromToken token 响应 → 凭据（保留旧 refresh_token / project_id；
// Google 也可能轮换 refresh）
func geminiCredentialFromToken(doc map[string]any, old *GeminiCredential) *GeminiCredential {
	expMs := nowMs() + 3600000
	if in, ok := doc["expires_in"]; ok && in != nil {
		if f, ok := toFloat(in); ok && f > 0 {
			expMs = time.Now().Unix()*1000 + int64(f*1000)
		}
	}
	c := &GeminiCredential{
		AccessToken:  strings.TrimSpace(strOf(doc, "access_token")),
		RefreshToken: strings.TrimSpace(strOf(doc, "refresh_token")),
		ExpiresAtMs:  expMs,
		Scope:        strings.TrimSpace(strOf(doc, "scope")),
		TokenType:    strings.TrimSpace(strOf(doc, "token_type")),
	}
	if c.TokenType == "" {
		c.TokenType = "Bearer"
	}
	if old != nil {
		if c.RefreshToken == "" {
			c.RefreshToken = old.RefreshToken
		}
		if c.Scope == "" {
			c.Scope = old.Scope
		}
		c.ProjectID = old.ProjectID
	}
	return c
}

// GeminiRefreshResult 刷新结果
type GeminiRefreshResult struct {
	OK         bool
	Credential *GeminiCredential
	HTTP       int
	Error      string
	Body       string
}

// GeminiRefreshToken 用 refresh_token 换新 token
func (a *App) GeminiRefreshToken(c *GeminiCredential) GeminiRefreshResult {
	if c == nil || strings.TrimSpace(c.RefreshToken) == "" {
		return GeminiRefreshResult{Error: "凭据里没有 refresh_token，无法自动续期（请重新粘贴 oauth_creds.json）"}
	}
	secret := a.GeminiOAuthClientSecret()
	if secret == "" {
		return GeminiRefreshResult{Error: "服务端未配置 Gemini CLI 的 OAuth client_secret（common/config.php 的 gemini_cli.client_secret），该渠道暂不可用"}
	}
	form := "client_id=" + url.QueryEscape(GeminiOAuthClientID) +
		"&client_secret=" + url.QueryEscape(secret) +
		"&refresh_token=" + url.QueryEscape(c.RefreshToken) +
		"&grant_type=refresh_token"
	httpCode, body, err := a.geminiHTTP(GeminiOAuthTokenURL, []HeaderKV{
		{"Content-Type", "application/x-www-form-urlencoded"},
		{"Accept", "application/json"},
	}, form, "POST")
	if err != nil {
		return GeminiRefreshResult{Error: "网络错误：" + err.Error()}
	}
	var j map[string]any
	if json.Unmarshal([]byte(body), &j) != nil {
		j = nil
	}
	at := strings.TrimSpace(strOf(j, "access_token"))
	if httpCode < 200 || httpCode >= 300 || at == "" {
		// 上游错误体可能回显 refresh_token 片段，一律先脱敏再外传
		secrets := []string{c.RefreshToken, c.AccessToken}
		rawMsg := firstNonEmptyStr(j, "error_description", "error")
		reason := "上游未返回说明"
		if rawMsg != "" {
			reason = GeminiMask(rawMsg, secrets)
		}
		return GeminiRefreshResult{
			HTTP:  httpCode,
			Error: "Google 拒绝刷新（HTTP " + strconv.Itoa(httpCode) + "）：" + reason,
			Body:  GeminiMask(body, secrets),
		}
	}
	return GeminiRefreshResult{OK: true, Credential: geminiCredentialFromToken(j, c), HTTP: httpCode}
}

// GeminiPersistCredential 把凭据密文回写 source_keys（keyID=0 时只返回，不落库）
func (a *App) GeminiPersistCredential(c *GeminiCredential, keyID int) {
	if keyID <= 0 {
		return
	}
	if enc, err := a.KeyEncrypt(GeminiSerializeCredential(c)); err == nil {
		a.DB.Exec("UPDATE source_keys SET key_value = ? WHERE id = ?", enc, keyID)
	}
}

// GeminiRefreshAndPersist 续期并回写（抢不到锁返回 nil，本次沿用旧 token，上游 401 会暴露）
func (a *App) GeminiRefreshAndPersist(c *GeminiCredential, keyID int) *GeminiCredential {
	if keyID <= 0 {
		res := a.GeminiRefreshToken(c)
		if !res.OK {
			return nil
		}
		return res.Credential
	}
	lockKey := "geminicli_refresh_lock:" + strconv.Itoa(keyID)
	locked, err := a.Redis.SetNX(lockKey, "1")
	if err != nil || !locked {
		return nil
	}
	a.Redis.Expire(lockKey, GeminiRefreshLockTTL)
	defer a.Redis.Del(lockKey)

	res := a.GeminiRefreshToken(c)
	if !res.OK || res.Credential == nil {
		return nil
	}
	a.GeminiPersistCredential(res.Credential, keyID)
	return res.Credential
}

// GeminiResolveCredential 取本次请求可用凭据（必要时先续期）；解析失败返回 nil
func (a *App) GeminiResolveCredential(plainKey string, sourceKeyID int) *GeminiCredential {
	c := GeminiParseCredential(plainKey)
	if c == nil {
		return nil
	}
	if !GeminiNeedsRefresh(c) || c.RefreshToken == "" {
		return c
	}
	if fresh := a.GeminiRefreshAndPersist(c, sourceKeyID); fresh != nil {
		return fresh
	}
	return c
}

// ---------------------------------------------------------------- 项目发现

// geminiProjectCacheKey 缓存键：用 refresh_token 指纹（access_token 每次续期都变，不能做键）
func geminiProjectCacheKey(c *GeminiCredential) string {
	seed := c.RefreshToken
	if seed == "" {
		seed = c.AccessToken
	}
	sum := sha1.Sum([]byte(seed))
	return "geminicli_project:" + hex.EncodeToString(sum[:])
}

// geminiProjectFromResponse 从 loadCodeAssist 响应里取项目号（string 或 {id:...} 两种形状都兜）
func geminiProjectFromResponse(doc map[string]any) string {
	v, ok := doc["cloudaicompanionProject"]
	if !ok || v == nil {
		return ""
	}
	switch x := v.(type) {
	case map[string]any:
		return strings.TrimSpace(strOf(x, "id"))
	case string:
		return strings.TrimSpace(x)
	}
	return ""
}

// geminiLoadPayload loadCodeAssist 请求体（照抄参考实现的 clientMetadata）
func geminiLoadPayload() map[string]any {
	return map[string]any{
		"cloudaicompanionProject": "",
		"metadata": map[string]any{
			"ideType":     "IDE_UNSPECIFIED",
			"platform":    "PLATFORM_UNSPECIFIED",
			"pluginType":  "GEMINI",
			"duetProject": "",
		},
	}
}

// GeminiLoadResult loadCodeAssist 结果
type GeminiLoadResult struct {
	OK      bool
	Project string
	HTTP    int
	Error   string
	Body    string
}

// GeminiLoadCodeAssist 调一次 loadCodeAssist（不缓存、不回写）
func (a *App) GeminiLoadCodeAssist(c *GeminiCredential) GeminiLoadResult {
	if c == nil || strings.TrimSpace(c.AccessToken) == "" {
		return GeminiLoadResult{Error: "凭据缺少 access_token，无法发现项目"}
	}
	raw, err := encodeJSON(geminiLoadPayload())
	if err != nil {
		return GeminiLoadResult{Error: "构造 loadCodeAssist 请求体失败"}
	}
	httpCode, body, ferr := a.geminiHTTP(GeminiCodeAssist+"/"+GeminiAPIVersion+":loadCodeAssist", []HeaderKV{
		{"Content-Type", "application/json"},
		{"Accept", "application/json"},
		{"Authorization", "Bearer " + c.AccessToken},
		{"X-Goog-Api-Client", GeminiAPIClient},
	}, string(raw), "POST")
	if ferr != nil {
		return GeminiLoadResult{Error: "网络错误：" + ferr.Error()}
	}
	var j map[string]any
	if json.Unmarshal([]byte(body), &j) != nil {
		j = nil
	}
	project := geminiProjectFromResponse(j)
	secrets := []string{c.AccessToken, c.RefreshToken}
	if httpCode < 200 || httpCode >= 300 {
		return GeminiLoadResult{
			HTTP:  httpCode,
			Error: "Google 拒绝 loadCodeAssist（HTTP " + strconv.Itoa(httpCode) + "）：" + GeminiMask(body, secrets),
			Body:  GeminiMask(body, secrets),
		}
	}
	if project == "" {
		return GeminiLoadResult{
			HTTP: httpCode,
			Error: "loadCodeAssist 未返回 cloudaicompanionProject：该 Google 账号可能尚未开通 Code Assist" +
				"（免费档需先在 Gemini CLI 里完成一次登录）",
			Body: GeminiMask(body, secrets),
		}
	}
	return GeminiLoadResult{OK: true, Project: project, HTTP: httpCode}
}

// GeminiEnsureProject 解析本次请求要用的项目号：凭据自带 → Redis → loadCodeAssist（并回写）
func (a *App) GeminiEnsureProject(c *GeminiCredential, keyID int) (string, string) {
	if own := strings.TrimSpace(c.ProjectID); own != "" {
		return own, ""
	}
	cacheKey := geminiProjectCacheKey(c)
	if cached, err := a.Redis.Get(cacheKey); err == nil && cached != "" {
		return cached, ""
	}
	r := a.GeminiLoadCodeAssist(c)
	if !r.OK {
		return "", r.Error
	}
	a.Redis.SetEX(cacheKey, GeminiProjectTTL, r.Project)
	// 项目号随凭据落库：下次请求不必再探测（写失败不影响本次请求）
	c.ProjectID = r.Project
	a.GeminiPersistCredential(c, keyID)
	return r.Project, ""
}

// ---------------------------------------------------------------- 请求构造

// geminicliEndpoint 推理端点
//
// base_url 可覆盖（末尾 :action 由 stream 决定），缺省走 Code Assist。
// base_url 里的 `:generateContent` / `:streamGenerateContent` 与 ?alt= 会被归一重建，
// 避免管理员粘错动作或重复 alt 参数。
func geminicliEndpoint(src map[string]any, stream bool) string {
	base := strings.TrimSpace(strOf(src, "base_url"))
	if base == "" {
		base = GeminiCodeAssist + "/" + GeminiAPIVersion
	}
	// 去掉 query/fragment
	if i := strings.IndexAny(base, "?#"); i >= 0 {
		base = base[:i]
	}
	for _, suffix := range []string{":generateContent", ":streamGenerateContent"} {
		base = strings.TrimSuffix(base, suffix)
	}
	base = strings.TrimRight(base, "/")
	action := "generateContent"
	if stream {
		action = "streamGenerateContent"
	}
	if stream {
		return base + ":" + action + "?alt=sse"
	}
	return base + ":" + action
}

// geminicliPlatform 伪装平台串
func geminicliPlatform() string { return "linux; x64" }

// geminicliAPIHeaders 上游请求头（源自定义头由 mergeExtraHeaders 统一追加）
func geminicliAPIHeaders(c *GeminiCredential, model string) []HeaderKV {
	if model == "" {
		model = "unknown"
	}
	return []HeaderKV{
		{"Content-Type", "application/json"},
		{"Accept", "application/json"},
		{"Authorization", "Bearer " + c.AccessToken},
		{"User-Agent", "GeminiCLI/" + GeminiCLIVersion + "/" + model + " (" + geminicliPlatform() + ")"},
		{"X-Goog-Api-Client", GeminiAPIClient},
	}
}

// geminicliGenerationConfig OpenAI 采样参数 → Gemini generationConfig
// （只映射语义等价项，不做猜测性补全）
func geminicliGenerationConfig(body map[string]any) map[string]any {
	cfg := map[string]any{}
	if v, ok := toFloat(body["temperature"]); ok {
		cfg["temperature"] = v
	}
	if v, ok := toFloat(body["top_p"]); ok {
		cfg["topP"] = v
	}
	if max := firstInt(body, "max_completion_tokens", "max_tokens"); max > 0 {
		cfg["maxOutputTokens"] = max
	}
	switch stop := body["stop"].(type) {
	case string:
		if stop != "" {
			cfg["stopSequences"] = []any{stop}
		}
	case []any:
		seq := make([]any, 0, len(stop))
		for _, v := range stop {
			if s, ok := v.(string); ok {
				seq = append(seq, s)
			}
		}
		if len(seq) > 0 {
			cfg["stopSequences"] = seq
		}
	}
	return cfg
}

// GeminiBuildRequest 构造 Code Assist 请求
func GeminiBuildRequest(src map[string]any, c *GeminiCredential, body map[string]any, stream bool) (*UpstreamRequest, error) {
	model := strings.TrimSpace(strOf(body, "model"))
	project := strings.TrimSpace(c.ProjectID)
	if model == "" {
		return nil, fmt.Errorf("缺少模型名")
	}
	if project == "" {
		return nil, fmt.Errorf("Gemini CLI 渠道缺少项目号：loadCodeAssist 未能发现 cloudaicompanionProject")
	}
	msgs, _ := body["messages"].([]any)
	conv := GeminiMessagesToContents(msgs)
	if len(conv.Contents) == 0 {
		return nil, fmt.Errorf("Gemini CLI 渠道请求缺少可用消息内容")
	}
	request := map[string]any{"contents": conv.Contents}
	if conv.SystemInstruction != nil {
		request["systemInstruction"] = conv.SystemInstruction
	}
	if cfg := geminicliGenerationConfig(body); len(cfg) > 0 {
		request["generationConfig"] = cfg
	}
	if tools := GeminiToolDeclarations(body["tools"]); tools != nil {
		request["tools"] = tools
	}
	raw, err := encodeJSON(map[string]any{"model": model, "project": project, "request": request})
	if err != nil {
		return nil, err
	}
	headers := geminicliAPIHeaders(c, model)
	headers = mergeExtraHeaders(headers, strOf(src, "extra_headers"))
	return &UpstreamRequest{URL: geminicliEndpoint(src, stream), Headers: headers, Payload: raw}, nil
}

// GeminiPrepareRequest 反代分派入口：解析凭据（必要时续期）→ 发现项目号 → 构造请求
func (a *App) GeminiPrepareRequest(src map[string]any, plainKey string, body map[string]any, stream bool) (*UpstreamRequest, error) {
	keyID := intOf(src, "_key_id")
	c := a.GeminiResolveCredential(plainKey, keyID)
	if c == nil || c.AccessToken == "" {
		return nil, fmt.Errorf("Gemini CLI 渠道凭据不可用：缺少 access_token，请重新粘贴 oauth_creds.json")
	}
	project, errMsg := a.GeminiEnsureProject(c, keyID)
	if errMsg != "" {
		return nil, fmt.Errorf("Gemini CLI 渠道%s", errMsg)
	}
	c.ProjectID = project
	return GeminiBuildRequest(src, c, body, stream)
}

// ---------------------------------------------------------------- 模型目录

// GeminiCatalogModels 静态模型表（顺序与参考实现一致，首项为缺省模型）
//
// 上游没有可用的模型列表接口（Code Assist 是私有平面），参考实现也是硬编码。
// 所有模型均为多模态文本模型，可接受图片输入，故 vision=true（与上游能力一致）。
func GeminiCatalogModels() []map[string]any {
	rows := [][2]string{
		{"gemini-3-flash-preview", "Gemini 3 Flash 预览版（参考实现的缺省模型）"},
		{"gemini-2.5-flash", "Gemini 2.5 Flash（稳定，低延迟）"},
		{"gemini-2.5-flash-lite", "Gemini 2.5 Flash Lite（最省额度）"},
		{"gemini-2.5-pro", "Gemini 2.5 Pro"},
		{"gemini-3-pro-preview", "Gemini 3 Pro 预览版"},
		{"gemini-3.1-pro-preview", "Gemini 3.1 Pro 预览版"},
		{"gemini-3.1-flash-lite-preview", "Gemini 3.1 Flash Lite 预览版"},
		{"gemini-3.5-flash", "Gemini 3.5 Flash"},
		{"gemini-3.6-flash", "Gemini 3.6 Flash"},
		{"gemini-3.7-flash", "Gemini 3.7 Flash"},
		{"gemini-3.8-flash", "Gemini 3.8 Flash"},
	}
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		out = append(out, map[string]any{"id": r[0], "name": r[0], "note": r[1], "vision": true})
	}
	return out
}

// GeminiProbeModels 「从 API 获取模型」入口
//
// 先续期 + 项目发现（真实连通性校验），再返回静态目录。
func (a *App) GeminiProbeModels(src map[string]any, key string, keyID int) IFlowProbeResult {
	url := GeminiCodeAssist + "/" + GeminiAPIVersion + ":loadCodeAssist"
	c := a.GeminiResolveCredential(key, keyID)
	if c == nil {
		return IFlowProbeResult{URL: url, Error: "凭据无法解析：请粘贴 ~/.gemini/oauth_creds.json 的完整内容" +
			"（需含 access_token / refresh_token）"}
	}
	if _, errMsg := a.GeminiEnsureProject(c, keyID); errMsg != "" {
		return IFlowProbeResult{URL: url, Error: errMsg}
	}
	models := GeminiCatalogModels()
	return IFlowProbeResult{OK: true, Models: models, URL: url, Count: len(models), Source: "static"}
}
