package app

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

// WorkBuddy 模型负载（busy）：调上游 /v2/chat/busy 批量查询每个模型的当前负载等级。
// 与插件 fetchModelBusy 一致：POST {models:[...]}，每批最多 50 个，按 busy_level 解析。

// workbuddyBusyLevelKnown 上游认可的负载等级；未知值归一成 unknown。
func workbuddyBusyLevelKnown(s string) string {
	switch s {
	case "idle", "normal", "busy", "congested", "unavailable", "unknown":
		return s
	}
	return "unknown"
}

// WorkBuddyFetchModelBusy 查询给定模型的负载等级，返回 modelID -> level。
func (a *App) WorkBuddyFetchModelBusy(plainCredential string, modelIDs []string) (map[string]string, string) {
	c := WorkBuddyParseCredential(plainCredential)
	if c == nil {
		return nil, "凭据无法解析：需要 accessToken（或完整 JSON）"
	}
	// 去重保序（插件 batchModelIds 同规则）
	seen := map[string]bool{}
	ids := make([]string, 0, len(modelIDs))
	for _, id := range modelIDs {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return map[string]string{}, ""
	}
	base := WorkBuddyChatBase(c.Domain)
	url := base + "/v2/chat/busy"
	levels := map[string]string{}
	for start := 0; start < len(ids); start += 50 {
		end := start + 50
		if end > len(ids) {
			end = len(ids)
		}
		body, _ := json.Marshal(map[string]any{"models": ids[start:end]})
		res := a.probeHTTP(http.MethodPost, url, workbuddyCatalogHeaders(a.workbuddyBillingHeaders(c)), body, 20*time.Second)
		if res.Err != nil {
			return levels, "请求失败：" + res.Err.Error()
		}
		if res.HTTP < 200 || res.HTTP >= 300 {
			return levels, "上游 HTTP " + Itoa(res.HTTP)
		}
		for k, v := range workbuddyParseBusyLevels(res.Body) {
			levels[k] = v
		}
	}
	return levels, ""
}

// workbuddyParseBusyLevels 解析响应里的 busy_level 列表（插件 parseBusyLevels 同规则）。
func workbuddyParseBusyLevels(body []byte) map[string]string {
	out := map[string]string{}
	var j map[string]any
	if json.Unmarshal(body, &j) != nil {
		return out
	}
	entries, _ := j["data"].([]any)
	for _, raw := range entries {
		m, _ := raw.(map[string]any)
		if m == nil {
			continue
		}
		id := strings.TrimSpace(strOf(m, "model"))
		if id == "" {
			continue
		}
		out[id] = workbuddyBusyLevelKnown(strOf(m, "busy_level"))
	}
	return out
}
