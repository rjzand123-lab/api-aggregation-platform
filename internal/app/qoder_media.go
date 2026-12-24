// Qoder 媒体能力：联网搜索、图片搜索、生图、生视频（protocol=qoder）。
//
// 这些付费能力都走网关/中心平面的 Encode=1 端点：body 为
// `{payload: JSON字符串, encodeVersion: "1"}` 的 Encode=1 编码，COSY 签名覆盖它。
package app

import (
	"encoding/json"
	"net/url"
	"strings"
	"time"
)

// qoderMediaPost 发一次 Encode=1 编码请求（body 为编码后的字节，签名覆盖它）
func (a *App) qoderMediaPost(rawURL string, c *QoderCredential, payload map[string]any, timeout time.Duration, accept string) ([]byte, string) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, "请求体编码失败"
	}
	encoded := []byte(QoderObjectEncode(string(raw)))
	headers, err := QoderCOSYHeaders(encoded, rawURL, qoderCOSYInputOf(c))
	if err != nil {
		return nil, err.Error()
	}
	headers = append(headers,
		HeaderKV{"Content-Type", "application/json"},
		HeaderKV{"Accept", accept},
		HeaderKV{"Accept-Encoding", "identity"},
		HeaderKV{"User-Agent", "qoder/" + QoderVersion},
	)
	res := a.probeHTTP("POST", rawURL, headers, encoded, timeout)
	if res.Err != nil {
		return nil, "连接 Qoder 服务失败：" + res.Err.Error()
	}
	if res.HTTP < 200 || res.HTTP >= 300 {
		return nil, "Qoder 服务返回 HTTP " + Itoa(res.HTTP)
	}
	return res.Body, ""
}

// QoderWebSearch 联网搜索：POST center/algo/api/v1/webSearch/oneSearch?Encode=1
func (a *App) QoderWebSearch(plain, query string) ([]map[string]any, string) {
	c := QoderParseCredential(plain)
	if c == nil {
		return nil, "Qoder 凭据无法解析"
	}
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, "缺少搜索关键词"
	}
	inner, _ := json.Marshal(map[string]any{
		"query":     query,
		"timeRange": "NoLimit",
		"contents":  map[string]any{"mainText": false, "markdownText": false, "summary": false},
	})
	rawURL := qoderCenterBase(QoderRegion(c)) + "/algo" + QoderWebSearchPath + "?Encode=1"
	body, errMsg := a.qoderMediaPost(rawURL, c, map[string]any{
		"payload":       string(inner),
		"encodeVersion": "1",
	}, 30*time.Second, "application/json")
	if errMsg != "" {
		return nil, errMsg
	}
	var doc map[string]any
	if json.Unmarshal(body, &doc) != nil || doc == nil {
		return nil, "联网搜索响应无法解析"
	}
	return qoderCollectWebResults(doc), ""
}

// qoderCollectWebResults 从搜索响应里抽取结果列表（兼容多层嵌套）
func qoderCollectWebResults(root map[string]any) []map[string]any {
	out := make([]map[string]any, 0, 8)
	var walk func(v any, depth int)
	walk = func(v any, depth int) {
		if depth > 5 || v == nil {
			return
		}
		switch x := v.(type) {
		case []any:
			for _, item := range x {
				if m, ok := item.(map[string]any); ok {
					title := strings.TrimSpace(firstNonEmptyStr(m, "title", "name"))
					link := strings.TrimSpace(firstNonEmptyStr(m, "url", "link"))
					snippet := strings.TrimSpace(firstNonEmptyStr(m, "snippet", "content", "summary", "description"))
					if title != "" || link != "" {
						out = append(out, map[string]any{
							"title": title, "url": link, "snippet": snippet,
						})
					}
				} else {
					walk(item, depth+1)
				}
			}
		case map[string]any:
			for _, k := range []string{"results", "items", "data", "list", "webPages", "value", "result", "searchResults"} {
				if inner, ok := x[k]; ok {
					walk(inner, depth+1)
				}
			}
		}
	}
	walk(root, 0)
	return out
}

// QoderSearchImages 图片搜索：POST pro/imageSearch?Encode=1
func (a *App) QoderSearchImages(plain, query string) ([]map[string]any, string) {
	c := QoderParseCredential(plain)
	if c == nil {
		return nil, "Qoder 凭据无法解析"
	}
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, "缺少搜索关键词"
	}
	inner, _ := json.Marshal(map[string]any{"query": query, "count": 5})
	rawURL := qoderGatewayBase(QoderRegion(c)) + "/algo/api/v2/service/pro/imageSearch?Encode=1"
	body, errMsg := a.qoderMediaPost(rawURL, c, map[string]any{
		"payload":       string(inner),
		"encodeVersion": "1",
		"requestId":     QoderUUID4(),
		"timestamp":     Itoa(int(time.Now().Unix())),
	}, 30*time.Second, "application/json")
	if errMsg != "" {
		return nil, errMsg
	}
	var doc map[string]any
	if json.Unmarshal(body, &doc) != nil || doc == nil {
		return nil, "图片搜索响应无法解析"
	}
	return qoderCollectWebResults(doc), ""
}

// QoderGenerateImage 生图：POST pro/generateImage?Encode=1，返回首个图片 URL
func (a *App) QoderGenerateImage(plain, prompt, size string) (string, string) {
	c := QoderParseCredential(plain)
	if c == nil {
		return "", "Qoder 凭据无法解析"
	}
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return "", "缺少生图提示词"
	}
	if size == "" {
		size = "1024x1024"
	}
	if !qoderImageSizeOK(size) {
		return "", "尺寸格式不正确（应形如 1024x1024）"
	}
	inner, _ := json.Marshal(map[string]any{
		"model":  "ge3i",
		"prompt": prompt,
		"size":   size,
	})
	rawURL := qoderGatewayBase(QoderRegion(c)) + "/algo/api/v2/service/pro/generateImage?Encode=1"
	body, errMsg := a.qoderMediaPost(rawURL, c, map[string]any{
		"payload":       string(inner),
		"encodeVersion": "1",
		"sessionId":     QoderUUID4(),
	}, 180*time.Second, "application/json")
	if errMsg != "" {
		return "", errMsg
	}
	var doc map[string]any
	if json.Unmarshal(body, &doc) != nil || doc == nil {
		return "", "生图响应无法解析"
	}
	for _, k := range []string{"url", "image_url", "imageUrl"} {
		if u := strings.TrimSpace(strOf(doc, k)); u != "" {
			return u, ""
		}
	}
	if data, ok := doc["data"].(map[string]any); ok {
		for _, k := range []string{"url", "image_url", "imageUrl", "oss_url"} {
			if u := strings.TrimSpace(strOf(data, k)); u != "" {
				return u, ""
			}
		}
	}
	return "", "生图响应没有图片 URL"
}

// qoderImageSizeOK 尺寸校验：仅 WxH 数字形式，宽高 64–8192
func qoderImageSizeOK(size string) bool {
	size = strings.ToLower(strings.TrimSpace(size))
	parts := strings.SplitN(size, "x", 2)
	if len(parts) != 2 {
		return false
	}
	var w, h int
	if _, err := fmtSscanInt(parts[0], &w); err != nil {
		return false
	}
	if _, err := fmtSscanInt(parts[1], &h); err != nil {
		return false
	}
	return w >= 64 && w <= 8192 && h >= 64 && h <= 8192
}

// fmtSscanInt 严格整数解析（不接受空串/小数/符号）
func fmtSscanInt(s string, out *int) (int, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, errBadInt
	}
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, errBadInt
		}
		n = n*10 + int(s[i]-'0')
	}
	*out = n
	return 1, nil
}

// errBadInt 整数解析失败标记
var errBadInt = fmtErr("bad int")

// fmtErr 简易错误类型
type fmtErr string

func (e fmtErr) Error() string { return string(e) }

// QoderSubmitVideo 生视频提交：POST pro/videos?Encode=1
func (a *App) QoderSubmitVideo(plain, prompt, size string, seconds float64) (map[string]any, string) {
	c := QoderParseCredential(plain)
	if c == nil {
		return nil, "Qoder 凭据无法解析"
	}
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return nil, "缺少视频提示词"
	}
	if size == "" {
		size = "1280x720"
	}
	if seconds <= 0 {
		seconds = 5
	}
	rawURL := qoderGatewayBase(QoderRegion(c)) + "/algo/api/v2/service/pro/videos?Encode=1"
	inner, _ := json.Marshal(map[string]any{
		"prompt":  prompt,
		"size":    size,
		"seconds": seconds,
	})
	body, errMsg := a.qoderMediaPost(rawURL, c, map[string]any{
		"payload":       string(inner),
		"encodeVersion": "1",
		"sessionId":     QoderUUID4(),
	}, 60*time.Second, "application/json")
	if errMsg != "" {
		return nil, errMsg
	}
	var doc map[string]any
	if json.Unmarshal(body, &doc) != nil || doc == nil {
		return nil, "视频提交响应无法解析"
	}
	return doc, ""
}

// qoderExtractTaskID 从视频提交响应提取任务 id
func qoderExtractTaskID(m map[string]any) string {
	for _, k := range []string{"task_id", "taskId", "id"} {
		if s := strings.TrimSpace(strOf(m, k)); s != "" {
			return s
		}
	}
	if data, ok := m["data"].(map[string]any); ok {
		for _, k := range []string{"task_id", "taskId", "id"} {
			if s := strings.TrimSpace(strOf(data, k)); s != "" {
				return s
			}
		}
	}
	return ""
}

// QoderPollVideo 轮询视频任务：GET pro/videos/{taskId}（COSY 签名）
func (a *App) QoderPollVideo(plain, taskID string) (map[string]any, string) {
	c := QoderParseCredential(plain)
	if c == nil {
		return nil, "Qoder 凭据无法解析"
	}
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return nil, "缺少任务 ID"
	}
	rawURL := qoderGatewayBase(QoderRegion(c)) + "/algo/api/v2/service/pro/videos/" + url.PathEscape(taskID)
	headers, err := QoderCOSYHeaders(nil, rawURL, qoderCOSYInputOf(c))
	if err != nil {
		return nil, err.Error()
	}
	headers = append(headers,
		HeaderKV{"Accept", "application/json"},
		HeaderKV{"Accept-Encoding", "identity"},
		HeaderKV{"User-Agent", "qoder/" + QoderVersion},
	)
	res := a.probeHTTP("GET", rawURL, headers, nil, 30*time.Second)
	if res.Err != nil {
		return nil, "连接 Qoder 服务失败：" + res.Err.Error()
	}
	if res.HTTP < 200 || res.HTTP >= 300 {
		return nil, "Qoder 服务返回 HTTP " + Itoa(res.HTTP)
	}
	var doc map[string]any
	if json.Unmarshal(res.Body, &doc) != nil || doc == nil {
		return nil, "视频状态响应无法解析"
	}
	return doc, ""
}
