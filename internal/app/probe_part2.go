// 本文件由 probe.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// ProbeSource 测试连接：发一条最简请求确认真能跑通
//
// 注意：不带 max_tokens（推理类模型会拒绝），messages 只有 'hi'，成本可忽略。
func (a *App) ProbeSource(src map[string]any) ProbeResult {
	key := a.probeKey(src)
	if key == "" {
		return ProbeResult{Message: "该源没有可用的上游密钥（请先填写并启用一个 Key）"}
	}
	models := jsonStrings(strOf(src, "models"))
	model := ""
	for _, m := range models {
		if m != "*" && m != "" {
			model = m
			break
		}
	}
	if model == "" {
		return ProbeResult{Message: "该源没有配置模型列表，无法测试"}
	}

	body := map[string]any{
		"model":    SourceMapModel(src, model),
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	}
	up, err := a.BuildRequest(src, key, body, false)
	if err != nil {
		return ProbeResult{Message: err.Error()}
	}
	res := a.ForwardOnce(src, up, false)
	if res.Err != nil {
		return ProbeResult{Message: "请求失败：" + res.Err.Error()}
	}
	if res.HTTP < 200 || res.HTTP >= 300 {
		detail := strings.TrimSpace(string(res.Body))
		if len(detail) > 200 {
			detail = detail[:200]
		}
		msg := fmt.Sprintf("上游 HTTP %d", res.HTTP)
		if detail != "" {
			msg += "：" + detail
		}
		if res.HTTP >= 300 && res.HTTP < 400 && res.Location != "" {
			msg += "（上游要求跳转到 " + res.Location + "，请把 base_url 改成最终地址）"
		}
		return ProbeResult{Message: msg}
	}
	return ProbeResult{
		OK:      true,
		Message: "连接正常",
		Model:   model,
		MS:      int(res.Duration.Milliseconds()),
	}
}

// ProbeBalance 查余额（DeepSeek 风格的 /user/balance）
func (a *App) ProbeBalance(src map[string]any) ProbeResult {
	key := a.probeKey(src)
	if key == "" {
		return ProbeResult{Message: "该源没有可用的上游密钥"}
	}
	balanceURL := strings.TrimSpace(strOf(src, "balance_url"))
	if balanceURL == "" {
		return ProbeResult{Message: "该源没有配置余额查询地址"}
	}
	headers := []HeaderKV{
		{"Accept", "application/json"},
		{"Authorization", "Bearer " + key},
	}
	res := a.probeHTTP(http.MethodGet, balanceURL, headers, nil, 20*time.Second)
	if res.Err != nil {
		return ProbeResult{Message: "请求失败：" + res.Err.Error()}
	}
	if res.HTTP < 200 || res.HTTP >= 300 {
		return ProbeResult{Message: fmt.Sprintf("上游 HTTP %d", res.HTTP)}
	}
	var j struct {
		IsAvailable  bool `json:"is_available"`
		BalanceInfos []struct {
			Currency     string `json:"currency"`
			TotalBalance string `json:"total_balance"`
		} `json:"balance_infos"`
	}
	if err := json.Unmarshal(res.Body, &j); err != nil {
		return ProbeResult{Message: "上游返回的不是预期 JSON"}
	}
	parts := make([]string, 0, len(j.BalanceInfos))
	for _, b := range j.BalanceInfos {
		parts = append(parts, b.TotalBalance+" "+b.Currency)
	}
	bal := strings.Join(parts, " / ")
	if bal == "" {
		bal = "0"
	}
	return ProbeResult{OK: true, Message: "查询成功", Balance: bal}
}
