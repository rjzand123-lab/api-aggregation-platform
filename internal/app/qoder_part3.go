// 本文件由 qoder.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// QoderBuildRequest 构造 Qoder 对话请求
//
// URL 用源 base_url（缺省走官方 chat 路径）。payload 是 Encode=1 编码后的裸字节，
// 签名覆盖的也是这份编码结果。
func QoderBuildRequest(src map[string]any, c *QoderCredential, body map[string]any) (*UpstreamRequest, error) {
	rawURL := strings.TrimSpace(strOf(src, "base_url"))
	if rawURL == "" {
		rawURL = QoderGateway + QoderChatPath
	}
	model := strings.TrimSpace(strOf(body, "model"))
	if model == "" {
		return nil, fmt.Errorf("缺少模型名")
	}
	jsonBody, err := json.Marshal(QoderPayload(body, model))
	if err != nil {
		return nil, fmt.Errorf("qoder: 请求体编码失败（可能含非法 UTF-8）: %w", err)
	}
	encoded := []byte(QoderEncodeBody(string(jsonBody)))

	headers, err := QoderCosyHeaders(encoded, rawURL, c)
	if err != nil {
		return nil, err
	}
	headers = append(headers,
		HeaderKV{"Content-Type", "application/json"},
		HeaderKV{"Accept", "text/event-stream"},
		HeaderKV{"Cache-Control", "no-cache"},
		HeaderKV{"Accept-Encoding", "identity"},
		HeaderKV{"X-Model-Key", model},
		HeaderKV{"X-Model-Source", "system"},
	)
	headers = mergeExtraHeaders(headers, strOf(src, "extra_headers"))
	return &UpstreamRequest{URL: rawURL, Headers: headers, Payload: encoded}, nil
}

// ---------------------------------------------------------------- 目录

// QoderNum 宽松取数字：数字或数字串都认
func qoderNum(v any) (float64, bool) {
	if f, ok := toFloat(v); ok {
		return f, true
	}
	if s, ok := v.(string); ok {
		if f, err := strconv.ParseFloat(strings.TrimSpace(s), 64); err == nil {
			return f, true
		}
	}
	return 0, false
}

// qoderBool 宽松取布尔：bool / 1 / "1" 认，其余 false（不猜）
func qoderBool(v any) (bool, bool) {
	switch x := v.(type) {
	case bool:
		return x, true
	case float64:
		if x == 1 {
			return true, true
		}
		if x == 0 {
			return false, true
		}
	case int64:
		if x == 1 {
			return true, true
		}
		if x == 0 {
			return false, true
		}
	case string:
		if x == "1" {
			return true, true
		}
		if x == "0" {
			return false, true
		}
	}
	return false, false
}

// qoderContextWindow 上下文窗口：优先 context_config 里最大的 token_count，其次 max_input_tokens
func qoderContextWindow(m map[string]any) int {
	best := 0
	if cfg, ok := m["context_config"].([]any); ok {
		for _, raw := range cfg {
			w, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if n, ok := qoderNum(w["token_count"]); ok && int(n) > best {
				best = int(n)
			}
		}
	}
	if best > 0 {
		return best
	}
	if n, ok := qoderNum(m["max_input_tokens"]); ok {
		return int(n)
	}
	return 0
}

// qoderNormalizeModels 归一 chat[] 条目
//
// 倍率取 price_factor（界面按 n× 显示），视觉只信 is_vl，思考只信 is_reasoning
// —— 不按模型名猜。
func qoderNormalizeModels(chat []any) []map[string]any {
	out := make([]map[string]any, 0, len(chat))
	for _, raw := range chat {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if enabled, known := qoderBool(m["enable"]); known && !enabled {
			continue
		}
		id := strings.TrimSpace(firstNonEmptyStr(m, "key", "model_key"))
		if id == "" {
			continue
		}
		name := firstNonEmptyStr(m, "display_name", "name")
		if name == "" {
			name = id
		}
		var multiplier any
		if f, ok := qoderNum(m["price_factor"]); ok {
			multiplier = f
		}
		vision, _ := qoderBool(m["is_vl"])
		reasoning, _ := qoderBool(m["is_reasoning"])
		maxTokens := 0
		if n, ok := qoderNum(m["max_output_tokens"]); ok {
			maxTokens = int(n)
		}
		out = append(out, map[string]any{
			"id":             id,
			"name":           name,
			"vision":         vision,
			"multiplier":     multiplier,
			"reasoning":      reasoning,
			"context_window": qoderContextWindow(m),
			"max_tokens":     maxTokens,
		})
	}
	return out
}
