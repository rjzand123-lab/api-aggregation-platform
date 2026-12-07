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

// TraeFallbackModels 兜底模型名（仅当倍率注册表拉不到时用）
//
// 键 = 上游内部 ID（请求必须用它），值 = IDE 界面显示名。
// 例：IDE 显示 DeepSeek-V4.1-Flash，但内部 ID 是 DeepSeek-V4-Flash。
//
// ⚠️ 兜底名单天生会过时——真实目录以倍率注册表的 config_name 为准，
// 这里只保证首次接入不至于空列表。
func TraeFallbackModels() [][2]string {
	return [][2]string{
		{"DeepSeek-V4-Flash", "DeepSeek-V4.1-Flash"},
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

// traeContextWindow 从 config 条目取上下文窗口
//
// 上游形状：context_window_tokens: {dev: 256000, max: 1000000}
//
// **2026-11-27 修正：改为取 dev（256000），不再取 max（1000000）。**
//
// 原实现取 max，理由是「dev 是开发版限制、偏小」。实测证明这个判断是错的：
// 拿 max=100 万填进 model_meta.context_window 后，预算模块算出「56 万字符
// ≈21 万 token 远小于 100 万」→ 判定完全安全 → 原样发给上游 → 上游接不住，
// 400~800ms 就返回一个 status=200 的空流，token_usage 事件根本不发。
// 结果 request_logs 里记成 prompt_tokens=0/completion_tokens=0（既不计费、
// 也看不出失败），2026-11-27 一天就有 38 条这样的记录、约 2009 万字符白跑。
//
// 数据佐证（当日 188 条 Trae 请求，按 prompt 字符数分档看零 token 占比）：
//
//	<10 万字符    0%
//	30-40 万     50%
//	>50 万       52.5%
//
// 分界正好落在 dev=256000 附近，说明**真实可用上限就是 dev**，max 是账号
// 理论上限、实际请求打不满。宁可按 dev 保守裁剪（多裁几轮历史），
// 也不要发出一个上游必然接不住的请求——后者的代价是用户白等 + 账单失真。
//
// 只有 max 没有 dev 时退回 max；都没有返回 0（=未知）。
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
