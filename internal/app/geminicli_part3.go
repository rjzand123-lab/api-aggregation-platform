// 本文件由 geminicli.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"encoding/json"
	"strconv"
	"strings"
)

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
