// WorkBuddy 付费能力：文生图、生视频（提交/轮询）、联网搜索。
// 协议依据 dsh-connect-workbuddy README/实测注释独立实现，不复制其代码。
package app

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

// workbuddyImageHeaders 生图/生视频/改图请求头：Bearer + JSON 客户端形状 + 身份头。
func (a *App) workbuddyImageHeaders(c *WorkBuddyCred) []HeaderKV {
	if c == nil {
		return nil
	}
	origin := WorkBuddyOrigin(c.Domain)
	h := []HeaderKV{
		{"Content-Type", "application/json"},
		{"Accept", "application/json"},
		{"Authorization", "Bearer " + c.AccessToken},
		{"Origin", origin},
		{"Referer", origin + "/"},
		{"User-Agent", workbuddyCatalogUA},
	}
	if c.UID != "" {
		h = append(h, HeaderKV{"X-User-Id", c.UID})
	} else {
		h = append(h, HeaderKV{"X-No-User-Id", "1"})
	}
	if c.EnterpriseID != "" {
		h = append(h, HeaderKV{"X-Enterprise-Id", c.EnterpriseID}, HeaderKV{"X-Tenant-Id", c.EnterpriseID})
	}
	if c.Domain != "" {
		h = append(h, HeaderKV{"X-Domain", c.Domain})
	}
	return h
}

// workbuddyMediaBase 媒体接口基址（与 chat 同域，按凭据 domain 选区）。
func workbuddyMediaBase(c *WorkBuddyCred) string {
	return WorkBuddyChatBase(c.Domain)
}

// workbuddyEnvelopeError 解析 {code,msg} 信封；code=0 视为成功。
func workbuddyEnvelopeError(res *UpstreamResponse) (map[string]any, string) {
	if res.Err != nil {
		return nil, "请求失败：" + res.Err.Error()
	}
	if res.HTTP < 200 || res.HTTP >= 300 {
		return nil, "上游 HTTP " + Itoa(res.HTTP)
	}
	var m map[string]any
	if json.Unmarshal(res.Body, &m) != nil {
		return nil, "上游响应不是 JSON"
	}
	if code := intOf(m, "code"); code != 0 {
		return nil, strings.TrimSpace(strOf(m, "msg")) + "（code " + Itoa(code) + "）"
	}
	return m, ""
}

// Trae 无同名函数；这里只做 WorkBuddy 媒体能力。

// WorkBuddyGenerateImage 文生图：POST /v2/images/generations，返回 URL 与实扣积分。
func (a *App) WorkBuddyGenerateImage(plainCredential, prompt, size, model string) (map[string]any, string) {
	c := WorkBuddyParseCredential(plainCredential)
	if c == nil || c.AccessToken == "" {
		return nil, "凭据无法解析：需要 accessToken（或完整 JSON）"
	}
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return nil, "请填写生图描述"
	}
	if strings.TrimSpace(model) == "" {
		model = "hunyuan-image-alpha"
	}
	body := map[string]any{"model": strings.TrimSpace(model), "prompt": prompt}
	if s := strings.TrimSpace(size); s != "" {
		body["size"] = s
	}
	if !strings.HasPrefix(strings.TrimSpace(model), "hunyuan-") && !strings.HasPrefix(strings.TrimSpace(model), "gemini-") {
		body["response_format"] = "b64_json"
	}
	raw, _ := encodeJSON(body)
	res := a.probeHTTP(http.MethodPost, workbuddyMediaBase(c)+"/v2/images/generations", a.workbuddyImageHeaders(c), raw, 120*time.Second)
	m, errMsg := workbuddyEnvelopeError(res)
	if errMsg != "" {
		return nil, errMsg
	}
	info, ok := m["data"].(map[string]any)
	if !ok {
		return nil, "上游未返回图片数据"
	}
	urls := []string{}
	if arr, ok := info["data"].([]any); ok {
		for _, it := range arr {
			if mm, ok := it.(map[string]any); ok {
				if u := strings.TrimSpace(strOf(mm, "url")); u != "" {
					urls = append(urls, u)
				}
			}
		}
	}
	credit := any(nil)
	if u, ok := info["usage"].(map[string]any); ok {
		credit = u["credit"]
	}
	return map[string]any{"urls": urls, "credit": credit, "model": body["model"], "request_id": m["request_id"]}, ""
}

// WorkBuddySubmitVideo 提交视频生成任务：POST /v2/videos/generations，返回 task id。
func (a *App) WorkBuddySubmitVideo(plainCredential, prompt, model, resolution, aspect, negative string, seconds float64) (map[string]any, string) {
	c := WorkBuddyParseCredential(plainCredential)
	if c == nil || c.AccessToken == "" {
		return nil, "凭据无法解析：需要 accessToken（或完整 JSON）"
	}
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return nil, "请填写视频描述"
	}
	if strings.TrimSpace(model) == "" {
		model = "kling-video-v3"
	}
	if seconds <= 0 {
		seconds = 5
	}
	extra := map[string]any{"enable_audio": true}
	if r := strings.TrimSpace(resolution); r != "" {
		extra["resolution"] = r
	}
	if ar := strings.TrimSpace(aspect); ar != "" {
		extra["aspect_ratio"] = ar
	}
	body := map[string]any{
		"prompt":           prompt,
		"model":            strings.TrimSpace(model),
		"seconds":          seconds,
		"negative_prompt":  strings.TrimSpace(negative),
		"watermark":        true,
		"extra_parameters": extra,
	}
	raw, _ := encodeJSON(body)
	res := a.probeHTTP(http.MethodPost, workbuddyMediaBase(c)+"/v2/videos/generations", a.workbuddyImageHeaders(c), raw, 120*time.Second)
	m, errMsg := workbuddyEnvelopeError(res)
	if errMsg != "" {
		return nil, errMsg
	}
	info, _ := m["data"].(map[string]any)
	return map[string]any{"task_id": strOf(info, "id"), "model": body["model"]}, ""
}

// WorkBuddyPollVideo 轮询视频任务：POST /v2/videos/tasks。
func (a *App) WorkBuddyPollVideo(plainCredential, taskID string) (map[string]any, string) {
	c := WorkBuddyParseCredential(plainCredential)
	if c == nil || c.AccessToken == "" {
		return nil, "凭据无法解析"
	}
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return nil, "缺少 task_id"
	}
	raw, _ := encodeJSON(map[string]any{"task_id": taskID})
	res := a.probeHTTP(http.MethodPost, workbuddyMediaBase(c)+"/v2/videos/tasks", a.workbuddyImageHeaders(c), raw, 60*time.Second)
	m, errMsg := workbuddyEnvelopeError(res)
	if errMsg != "" {
		return nil, errMsg
	}
	info, _ := m["data"].(map[string]any)
	return map[string]any{"status": strOf(info, "status"), "data": info}, ""
}

// WorkBuddyWebSearch 联网搜索：POST /agenttool/v1/search（结构化结果）。
func (a *App) WorkBuddyWebSearch(plainCredential, query string, maxResults int) (map[string]any, string) {
	c := WorkBuddyParseCredential(plainCredential)
	if c == nil || c.AccessToken == "" {
		return nil, "凭据无法解析：需要 accessToken（或完整 JSON）"
	}
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, "请填写搜索关键词"
	}
	if maxResults <= 0 || maxResults > 20 {
		maxResults = 8
	}
	body := map[string]any{"query": query, "max_results": maxResults}
	raw, _ := encodeJSON(body)
	headers := []HeaderKV{
		{"Content-Type", "application/json"},
		{"Accept", "application/json"},
		{"Authorization", "Bearer " + c.AccessToken},
	}
	res := a.probeHTTP(http.MethodPost, WorkBuddyChatBase(c.Domain)+"/agenttool/v1/search", headers, raw, 60*time.Second)
	if res.Err != nil {
		return nil, "搜索请求失败：" + res.Err.Error()
	}
	if res.HTTP < 200 || res.HTTP >= 300 {
		return nil, "搜索上游 HTTP " + Itoa(res.HTTP)
	}
	var m map[string]any
	if json.Unmarshal(res.Body, &m) != nil {
		return nil, "搜索响应不是 JSON"
	}
	if code := intOf(m, "code"); code != 0 {
		return nil, strings.TrimSpace(strOf(m, "msg")) + "（code " + Itoa(code) + "）"
	}
	var rawItems []any
	if data, ok := m["data"].(map[string]any); ok {
		rawItems, _ = data["results"].([]any)
	}
	if rawItems == nil {
		rawItems, _ = m["results"].([]any)
	}
	items := make([]map[string]any, 0, len(rawItems))
	for _, it := range rawItems {
		mm, ok := it.(map[string]any)
		if !ok {
			continue
		}
		u := strings.TrimSpace(strOf(mm, "url"))
		if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
			continue
		}
		items = append(items, map[string]any{
			"url": u, "title": strOf(mm, "title"),
			"snippet": strOf(mm, "snippet"), "date": strOf(mm, "date"),
		})
	}
	return map[string]any{"results": items}, ""
}
