// 本文件由 qoder.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

// QoderProbeModels 从 Qoder 拉一次模型目录
func (a *App) QoderProbeModels(src map[string]any, key string, keyID int) IFlowProbeResult {
	rawURL := QoderGateway + QoderModelPath
	c := a.QoderResolveCredential(key, keyID)
	if c == nil || c.Token == "" || c.UID == "" {
		return IFlowProbeResult{URL: rawURL, Error: "凭据无法解析（缺少 token 或 uid），请重新登录 Qoder"}
	}
	headers, err := QoderCosyHeaders(nil, rawURL, c)
	if err != nil {
		return IFlowProbeResult{URL: rawURL, Error: "生成 Qoder 签名失败：" + err.Error()}
	}
	headers = append(headers,
		HeaderKV{"Accept", "application/json"},
		HeaderKV{"User-Agent", "qoder-connect"},
	)
	headers = mergeExtraHeaders(headers, strOf(src, "extra_headers"))

	res := a.probeHTTP("GET", rawURL, headers, nil, 30*time.Second)
	if res.Err != nil {
		return IFlowProbeResult{URL: rawURL, Error: "请求失败：" + res.Err.Error()}
	}
	body := string(res.Body)
	if res.HTTP < 200 || res.HTTP >= 300 {
		brief := truncateString(strings.Join(strings.Fields(body), " "), 160)
		msg := "HTTP " + strconv.Itoa(res.HTTP) + "：无法获取模型目录"
		if brief != "" {
			msg += "（" + brief + "）"
		}
		return IFlowProbeResult{URL: rawURL, Error: msg}
	}
	var j map[string]any
	if json.Unmarshal([]byte(body), &j) != nil || j == nil {
		return IFlowProbeResult{URL: rawURL, Error: "响应不是 Qoder 模型目录（无 chat 数组）"}
	}
	chat, ok := j["chat"].([]any)
	if !ok {
		return IFlowProbeResult{URL: rawURL, Error: "响应不是 Qoder 模型目录（无 chat 数组）"}
	}
	models := qoderNormalizeModels(chat)
	if len(models) == 0 {
		return IFlowProbeResult{URL: rawURL, Error: "目录里没有可用模型（可能凭据失效或客户端版本过旧）"}
	}
	return IFlowProbeResult{OK: true, Models: models, URL: rawURL, Count: len(models), Source: "upstream"}
}
