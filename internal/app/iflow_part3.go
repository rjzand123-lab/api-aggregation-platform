// 本文件由 iflow.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

// IFlowRemoteModels 用给定 Key 打一次 GET /v1/models。
//
// 401/403/5xx/网络错误、端点不存在（404/405）、响应非标准 data[] 一律报错——
// 绝不拿内置表冒充上游目录，否则管理员会以为上游有这些模型。
func (a *App) IFlowRemoteModels(apiKey string, useProxy bool) IFlowProbeResult {
	up := &UpstreamRequest{
		URL: IFlowModelsURL,
		Headers: []HeaderKV{
			{"Authorization", "Bearer " + apiKey},
			{"Accept", "application/json"},
			{"User-Agent", IFlowUserAgent},
		},
	}
	res := a.probeHTTP(http.MethodGet, up.URL, up.Headers, nil, 20*time.Second)
	if res.Err != nil {
		return IFlowProbeResult{
			URL: IFlowModelsURL, Source: "static", Count: 0,
			Error: "请求 iFlow 模型列表失败：" + res.Err.Error() + "（请检查服务器出网/代理设置）",
		}
	}
	if res.HTTP == 404 || res.HTTP == 405 {
		return IFlowProbeResult{URL: IFlowModelsURL, Count: 0,
			Error: "上游不提供模型目录（GET /v1/models 返回 " + strconv.Itoa(res.HTTP) + "）；请在源配置里手动填写模型名"}
	}
	body := string(res.Body)
	if res.HTTP < 200 || res.HTTP >= 300 {
		return IFlowProbeResult{URL: IFlowModelsURL, Source: "static", Count: 0, Error: iflowUpstreamError(body, res.HTTP)}
	}
	models, errMsg, fallback := iflowRemotePayload(body)
	if fallback || errMsg != "" {
		return IFlowProbeResult{URL: IFlowModelsURL, Source: "static", Count: 0, Error: errMsg}
	}
	return IFlowProbeResult{OK: true, Models: models, URL: IFlowModelsURL, Count: len(models), Source: "upstream"}
}

// firstNonEmptyStr 取第一个非空字符串字段（PHP 的 ?? 链等价）
func firstNonEmptyStr(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v := strOf(m, k); strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
