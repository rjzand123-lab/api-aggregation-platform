// Qoder 对话请求构造（protocol=qoder）。
//
// URL 用源 base_url（缺省走官方 chat 路径）；payload 是 Encode=1 编码后的
// 裸字节，COSY 签名覆盖的也是这份编码结果。
package app

import (
	"encoding/json"
	"fmt"
	"strings"
)

// qoderChatHeaders 对话请求固定头（与 OFM signCosy 的 chat 请求头一致）
func qoderChatHeaders(c *QoderCredential, rawURL string, encoded []byte, modelKey string) ([]HeaderKV, error) {
	headers, err := QoderCOSYHeaders(encoded, rawURL, qoderCOSYInputOf(c))
	if err != nil {
		return nil, err
	}
	headers = append(headers,
		HeaderKV{"Content-Type", "application/json"},
		HeaderKV{"Accept", "text/event-stream"},
		HeaderKV{"Accept-Encoding", "identity"},
		HeaderKV{"Cache-Control", "no-cache"},
		HeaderKV{"X-Model-Key", modelKey},
		HeaderKV{"X-Model-Source", "system"},
	)
	return headers, nil
}

// QoderBuildRequest 构造 Qoder 对话请求
func (a *App) QoderBuildRequest(src map[string]any, c *QoderCredential, body map[string]any) (*UpstreamRequest, error) {
	rawURL := strings.TrimSpace(strOf(src, "base_url"))
	if rawURL == "" {
		rawURL = qoderChatURL(QoderRegion(c))
	}
	model := strings.TrimSpace(strOf(body, "model"))
	if model == "" {
		return nil, fmt.Errorf("缺少模型名")
	}
	payload := qoderWirePayload(a, src, c, body, model)
	jsonBody, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("qoder: 请求体编码失败（可能含非法 UTF-8）: %w", err)
	}
	encoded := []byte(QoderObjectEncode(string(jsonBody)))

	headers, err := qoderChatHeaders(c, rawURL, encoded, model)
	if err != nil {
		return nil, err
	}
	headers = mergeExtraHeaders(headers, strOf(src, "extra_headers"))
	return &UpstreamRequest{URL: rawURL, Headers: headers, Payload: encoded}, nil
}

// qoderDecodeSent 从已发出的 Encode=1 请求体里还原 JSON（排队重试复用身份）
func qoderDecodeSent(up *UpstreamRequest) map[string]any {
	if up == nil || len(up.Payload) == 0 {
		return nil
	}
	plain, ok := QoderObjectDecode(string(up.Payload))
	if !ok {
		return nil
	}
	var m map[string]any
	if json.Unmarshal([]byte(plain), &m) != nil || m == nil {
		return nil
	}
	return m
}
