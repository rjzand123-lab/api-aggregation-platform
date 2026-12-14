// 本文件由 trae_rates.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

// TraeFetchRatesMap 拉一次倍率注册表（分批，单批失败不影响其它批）
func (a *App) TraeFetchRatesMap(c map[string]any, functions []string) TraeRatesResult {
	gateway := strings.TrimRight(strings.TrimSpace(strOf(c, "gateway")), "/")
	if !traeGatewayAllowed(gateway) {
		return TraeRatesResult{Map: map[string]traeRateInfo{}, Error: "Trae 凭据里的 gateway 不是官方域名，已拒绝"}
	}
	url := gateway + "/api/ide/v1/batch_get_detail_param"
	cleaned := make([]string, 0, len(functions))
	for _, f := range functions {
		if f = strings.TrimSpace(f); f != "" {
			cleaned = append(cleaned, f)
		}
	}
	if len(cleaned) == 0 {
		return TraeRatesResult{Map: map[string]traeRateInfo{}, Error: "没有可查询的 function 槽位", URL: url}
	}
	headers := a.traeRatesHeaders(c)
	out := map[string]traeRateInfo{}
	errs := make([]string, 0, 2)
	for start := 0; start < len(cleaned); start += traeRateChunk {
		end := start + traeRateChunk
		if end > len(cleaned) {
			end = len(cleaned)
		}
		// 响应 ~1.4MB，上游实测 0.4~27s，超时给足
		res := a.probeHTTP(http.MethodPost, url, headers, traeRateBody(cleaned[start:end]), 45*time.Second)
		if res.Err != nil {
			errs = append(errs, "连不上 Trae 网关："+res.Err.Error())
			continue
		}
		if res.HTTP < 200 || res.HTTP >= 300 {
			errs = append(errs, "HTTP "+Itoa(res.HTTP)+"（token 可能已过期）")
			continue
		}
		var doc map[string]any
		if json.Unmarshal(res.Body, &doc) != nil {
			errs = append(errs, "返回的不是 JSON")
			continue
		}
		for id, info := range TraeParseRates(doc) {
			out[id] = info
		}
	}
	errMsg := ""
	if len(out) == 0 && len(errs) > 0 {
		errMsg = strings.Join(uniqueStrings(errs), "；")
	}
	return TraeRatesResult{Map: out, Error: errMsg, URL: url}
}

// uniqueStrings 去重保序
func uniqueStrings(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// TraeFallbackModels 兜底模型名（仅当倍率注册表拉不到时用）。
//
// 键=上游内部 ID，值=IDE 显示名。2026-12-14 实测 4.1 是独立配置、
// v4-flash 已 switch=false，故拆成两条。真实目录以注册表为准，这里只保证不空。
func TraeFallbackModels() [][2]string {
	return [][2]string{
		{"deepseek-v4.1-flash", "DeepSeek-V4.1-Flash"},
		{"DeepSeek-V4-Flash", "DeepSeek-V4-Flash"},
		{"DeepSeek-V4-Pro", "DeepSeek-V4-Pro"},
		{"glm-5.3", "GLM-5.3"},
		{"glm-5.3-flash", "GLM-5.3-Flash"},
		{"kimi-k3", "Kimi-K3"},
		{"kimi-k2.8-preview", "Kimi-K2.8-Preview"},
		{"qwen3.8-max", "Qwen3.8-Max"},
		{"qwen3.8-flash", "Qwen3.8-Flash"},
		{"minimax-m3", "MiniMax-M3"},
		{"doubao-seed-2.1-pro", "Doubao-Seed-2.1-Pro"},
	}
}

// traeCatalogFunctions 要查询的 function 槽位：
// Trae CN 的三个分组 + 凭据里的默认槽位（去重）
func TraeCatalogFunctions(c map[string]any) []string {
	slots := []string{"solo_agent", "chat_v3", "builder_v3"}
	if f := strings.TrimSpace(strOf(c, "function")); f != "" {
		slots = append(slots, f)
	}
	return uniqueStrings(slots)
}

// traeContextWindow 从 config 条目取上下文窗口：取 dev 而非 max。
//
// 实测取 max 会让预算判定「大请求安全」→ 上游接不住返回空流（2026-11-27
// 一天 38 条零 token）。真实可用上限就是 dev，详见 wiki 卡片「Trae 协议族」。
func traeContextWindow(entry map[string]any) int {
	cw := mapOfAny(entry["context_window_tokens"])
	if cw == nil {
		return 0
	}
	if n := intOf(cw, "dev"); n > 0 {
		return n
	}
	return intOf(cw, "max")
}
