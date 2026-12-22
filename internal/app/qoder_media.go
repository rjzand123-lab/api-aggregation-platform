// Qoder 付费能力：联网搜索、图片搜索、生图、生视频（提交/轮询）。
// 协议依据 dsh-provider-qoder 的端点与请求体结构独立实现，不复制其代码。
package app

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

// qoderCenterBase Qoder 中心网关（搜索/图片上传走它）。
func qoderCenterBase() string { return "https://gateway.qoder.com.cn" }

// qoderProURL 构造 Qoder pro 服务端点。
func qoderProURL(path string) string {
	return qoderCenterBase() + "/algo" + path + "?Encode=1"
}

// qoderMediaPost 发一次 Encode=1 编码请求：body 为编码后的字节，签名覆盖它。
func (a *App) qoderMediaPost(rawURL string, c *QoderCredential, payload map[string]any, timeout time.Duration, accept string) ([]byte, string) {
	jsonBody, err := json.Marshal(payload)
	if err != nil {
		return nil, "请求体编码失败"
	}
	encoded := []byte(QoderEncodeBody(string(jsonBody)))
	headers, err := QoderCosyHeaders(encoded, rawURL, c)
	if err != nil {
		return nil, "Qoder 签名失败：" + err.Error()
	}
	headers = append(headers,
		HeaderKV{"Content-Type", "application/json"},
		HeaderKV{"Accept", accept},
		HeaderKV{"Accept-Encoding", "identity"},
		HeaderKV{"User-Agent", "qoder/" + QoderCosyVersion},
	)
	res := a.probeHTTP(http.MethodPost, rawURL, headers, encoded, timeout)
	if res.Err != nil {
		return nil, "请求失败：" + res.Err.Error()
	}
	if res.HTTP < 200 || res.HTTP >= 300 {
		return nil, "上游 HTTP " + Itoa(res.HTTP)
	}
	return res.Body, ""
}

// QoderWebSearch 联网搜索：POST /algo/api/v1/webSearch/oneSearch。
func (a *App) QoderWebSearch(plain, query string) ([]map[string]any, string) {
	c := QoderParseCredential(plain)
	if c == nil || strings.TrimSpace(c.Token) == "" {
		return nil, "Qoder 凭据无法解析（缺少 token）"
	}
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, "请填写搜索关键词"
	}
	inner, _ := json.Marshal(map[string]any{
		"query": query, "timeRange": "NoLimit",
		"contents": map[string]any{"mainText": false, "markdownText": false, "summary": false},
	})
	ri := strings.TrimSpace(c.UID)
	_ = ri
	payload := map[string]any{"payload": string(inner), "encodeVersion": "1"}
	raw, errMsg := a.qoderMediaPost(qoderCenterBase()+"/algo/api/v1/webSearch/oneSearch?Encode=1", c, payload, 60*time.Second, "application/json")
	if errMsg != "" {
		return nil, errMsg
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return nil, "搜索响应不是 JSON"
	}
	items := qoderCollectWebResults(m)
	return items, ""
}

// qoderCollectWebResults 从搜索响应里抽取结果列表（兼容多层嵌套）。
func qoderCollectWebResults(root map[string]any) []map[string]any {
	out := make([]map[string]any, 0, 8)
	var walk func(v any, depth int)
	walk = func(v any, depth int) {
		if depth > 4 || v == nil {
			return
		}
		switch t := v.(type) {
		case []any:
			for _, it := range t {
				if mm, ok := it.(map[string]any); ok {
					u := strings.TrimSpace(strOf(mm, "url"))
					if u == "" {
						u = strings.TrimSpace(strOf(mm, "link"))
					}
					if strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
						out = append(out, map[string]any{
							"url": u, "title": strOf(mm, "title"),
							"snippet": strOf(mm, "snippet"), "date": strOf(mm, "date"),
						})
						continue
					}
				}
				walk(it, depth+1)
			}
		case map[string]any:
			for _, it := range t {
				if _, ok := it.(string); ok {
					continue
				}
				walk(it, depth+1)
			}
		}
	}
	walk(root, 0)
	return out
}

// QoderSearchImages 图片搜索：POST /algo/api/v2/service/pro/imageSearch？(kind=imageSearch)
// 注：图片搜索与生图走同一 pro 网关不同 kind，路径由上游下发；这里用 imageSearch。
func (a *App) QoderSearchImages(plain, query string) ([]map[string]any, string) {
	c := QoderParseCredential(plain)
	if c == nil || strings.TrimSpace(c.Token) == "" {
		return nil, "Qoder 凭据无法解析（缺少 token）"
	}
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, "请填写图片搜索关键词"
	}
	inner, _ := json.Marshal(map[string]any{"query": query, "count": 5})
	payload := map[string]any{"payload": string(inner), "encodeVersion": "1", "requestId": QoderUUID4(), "timestamp": Itoa(int(time.Now().Unix()))}
	raw, errMsg := a.qoderMediaPost(qoderProURL("/api/v2/service/pro/imageSearch"), c, payload, 60*time.Second, "application/json")
	if errMsg != "" {
		return nil, errMsg
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return nil, "图片搜索响应不是 JSON"
	}
	if code := intOf(m, "code"); code != 0 && code != 200 {
		msg := strings.TrimSpace(strOf(m, "message"))
		if msg == "" {
			msg = strings.TrimSpace(strOf(m, "msg"))
		}
		if msg != "" {
			return nil, msg + "（code " + Itoa(code) + "）"
		}
	}
	out := make([]map[string]any, 0, 5)
	if arr, ok := m["data"].([]any); ok {
		for _, it := range arr {
			if mm, ok := it.(map[string]any); ok {
				u := strings.TrimSpace(strOf(mm, "url"))
				if u == "" {
					u = strings.TrimSpace(strOf(mm, "imageUrl"))
				}
				if strings.HasPrefix(u, "http") {
					out = append(out, map[string]any{"url": u, "title": strOf(mm, "title")})
				}
			}
		}
	}
	return out, ""
}

// QoderGenerateImage 生图：POST /algo/api/v2/service/pro/generateImage，返回首个图片 URL。
func (a *App) QoderGenerateImage(plain, prompt, size string) (string, string) {
	c := QoderParseCredential(plain)
	if c == nil || strings.TrimSpace(c.Token) == "" {
		return "", "Qoder 凭据无法解析（缺少 token）"
	}
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return "", "请填写生图描述"
	}
	if strings.TrimSpace(size) == "" {
		size = "1024x1024"
	}
	if !qoderImageSizeOK(size) {
		return "", "图片尺寸需为 WxH 形式，例如 1024x1024"
	}
	inner, _ := json.Marshal(map[string]any{
		"model": "ge3i", "prompt": prompt, "size": size,
		"metadata": map[string]any{"business": map[string]any{
			"product": "cli", "version": QoderCosyVersion, "type": "text2img",
			"stage": "start", "id": QoderUUID4(), "model_key": "ge3i", "begin_at": nowMs(),
		}},
	})
	payload := map[string]any{"payload": string(inner), "encodeVersion": "1", "sessionId": qoderSessionIDFromSrc(plain), "requestId": QoderUUID4()}
	raw, errMsg := a.qoderMediaPost(qoderProURL("/api/v2/service/pro/generateImage"), c, payload, 180*time.Second, "application/json")
	if errMsg != "" {
		return "", errMsg
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return "", "生图响应不是 JSON"
	}
	if arr, ok := m["data"].([]any); ok && len(arr) > 0 {
		if mm, ok := arr[0].(map[string]any); ok {
			if u := strings.TrimSpace(strOf(mm, "url")); u != "" {
				return u, ""
			}
		}
	}
	return "", "上游未返回图片地址"
}

// qoderImageSizeOK 尺寸校验：仅 WxH 数字形式，宽高 64–8192。
func qoderImageSizeOK(size string) bool {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(size)), "x")
	if len(parts) != 2 {
		return false
	}
	for _, p := range parts {
		n := 0
		for _, ch := range p {
			if ch < '0' || ch > '9' {
				return false
			}
			n = n*10 + int(ch-'0')
			if n > 8192 {
				return false
			}
		}
		if n < 64 {
			return false
		}
	}
	return true
}

// qoderSessionIDFromSrc 为生图/视频派生稳定会话 ID（按凭据文本指纹）。
func qoderSessionIDFromSrc(seed string) string {
	fp := hashStr("qoder-media:" + seed)
	if len(fp) >= 32 {
		return fp[0:8] + "-" + fp[8:12] + "-" + fp[12:16] + "-" + fp[16:20] + "-" + fp[20:32]
	}
	return QoderUUID4()
}

// QoderSubmitVideo 生视频提交：POST /algo/api/v2/service/pro/videos。
func (a *App) QoderSubmitVideo(plain, prompt, size string, seconds float64) (map[string]any, string) {
	c := QoderParseCredential(plain)
	if c == nil || strings.TrimSpace(c.Token) == "" {
		return nil, "Qoder 凭据无法解析（缺少 token）"
	}
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return nil, "请填写视频描述"
	}
	if seconds <= 0 {
		seconds = 5
	}
	rid := QoderUUID4()
	innerMap := map[string]any{
		"model": "ge3i-video", "prompt": prompt, "seconds": Itoa(int(seconds)),
		"metadata": map[string]any{"business": map[string]any{
			"product": "cli", "version": QoderCosyVersion, "type": "text2video",
			"stage": "start", "id": rid, "model_key": "ge3i-video", "begin_at": nowMs(),
		}},
	}
	if strings.TrimSpace(size) != "" {
		innerMap["size"] = strings.TrimSpace(size)
	}
	inner, _ := json.Marshal(innerMap)
	payload := map[string]any{"payload": string(inner), "encodeVersion": "1", "sessionId": qoderSessionIDFromSrc(plain), "requestId": rid}
	raw, errMsg := a.qoderMediaPost(qoderProURL("/api/v2/service/pro/videos"), c, payload, 120*time.Second, "application/json")
	if errMsg != "" {
		return nil, errMsg
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return nil, "视频提交响应不是 JSON"
	}
	taskID := qoderExtractTaskID(m)
	return map[string]any{"task_id": taskID}, ""
}

// qoderExtractTaskID 从视频提交响应提取任务 id。
func qoderExtractTaskID(m map[string]any) string {
	for _, k := range []string{"task_id", "taskId", "id"} {
		if v := strings.TrimSpace(strOf(m, k)); v != "" {
			return v
		}
	}
	if d, ok := m["data"].(map[string]any); ok {
		for _, k := range []string{"task_id", "taskId", "id"} {
			if v := strings.TrimSpace(strOf(d, k)); v != "" {
				return v
			}
		}
	}
	return ""
}

// QoderPollVideo 轮询视频任务：GET /algo/api/v2/service/pro/videos/{taskId}（COSY 签名）。
func (a *App) QoderPollVideo(plain, taskID string) (map[string]any, string) {
	c := QoderParseCredential(plain)
	if c == nil || strings.TrimSpace(c.Token) == "" {
		return nil, "Qoder 凭据无法解析（缺少 token）"
	}
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return nil, "缺少 task_id"
	}
	rawURL := qoderProURL("/api/v2/service/pro/videos/" + urlPathEscape(taskID))
	rawURL = strings.Replace(rawURL, "?Encode=1", "", 1)
	headers, err := QoderCosyHeaders(nil, rawURL, c)
	if err != nil {
		return nil, "Qoder 签名失败：" + err.Error()
	}
	headers = append(headers, HeaderKV{"Accept", "application/json"}, HeaderKV{"User-Agent", "qoder/" + QoderCosyVersion})
	res := a.probeHTTP(http.MethodGet, rawURL, headers, nil, 60*time.Second)
	if res.Err != nil {
		return nil, "请求失败：" + res.Err.Error()
	}
	if res.HTTP < 200 || res.HTTP >= 300 {
		return nil, "上游 HTTP " + Itoa(res.HTTP)
	}
	var m map[string]any
	if json.Unmarshal(res.Body, &m) != nil {
		return nil, "轮询响应不是 JSON"
	}
	status := strOf(m, "status")
	if status == "" {
		if d, ok := m["data"].(map[string]any); ok {
			status = strOf(d, "status")
		}
	}
	return map[string]any{"status": status, "data": m["data"]}, ""
}
