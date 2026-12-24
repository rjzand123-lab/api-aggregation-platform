// 通用 JSON 取值/转换辅助：被入站协议适配器共用，避免各适配器重复实现。
package adapters

import (
	"encoding/json"
	"fmt"
	"strings"

	"aiapigo/internal/proto"
)

// asMap 将 any 转为 map[string]any
func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

// asSlice 将 any 转为 []any
func asSlice(v any) []any {
	s, _ := v.([]any)
	return s
}

// asStr 将 any 转为字符串（非字符串返回空）
func asStr(v any) string {
	s, _ := v.(string)
	return s
}

// asInt 将 JSON 数字（float64/整数）转为 int
func asInt(v any) (int, bool) {
	switch n := v.(type) {
	case float64:
		return int(n), true
	case int:
		return n, true
	case int64:
		return int(n), true
	case json.Number:
		i, err := n.Int64()
		return int(i), err == nil
	}
	return 0, false
}

// asFloat 将 JSON 数字转为 float64
func asFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}

// rawJSON 将 any 序列化为原始 JSON（nil 返回 nil）
func rawJSON(v any) json.RawMessage {
	if v == nil {
		return nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return b
}

// stringList 将 []any 转为字符串列表（忽略非字符串项）
func stringList(v any) []string {
	items := asSlice(v)
	if len(items) == 0 {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, it := range items {
		if s, ok := it.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// parseDataURL 解析 data:<mime>;base64,<data> 形式，返回 MIME 与数据；非 data URL 返回 false
func parseDataURL(s string) (mime, data string, ok bool) {
	if !strings.HasPrefix(s, "data:") {
		return "", "", false
	}
	rest := strings.TrimPrefix(s, "data:")
	head, body, found := strings.Cut(rest, ",")
	if !found {
		return "", "", false
	}
	mime, _, _ = strings.Cut(head, ";")
	return mime, body, true
}

// mediaFromURL 根据 URL/data URL 构造 MediaRef（引用不复制大块数据）
func mediaFromURL(url, fallbackMIME string) *proto.MediaRef {
	if url == "" {
		return nil
	}
	if mime, data, ok := parseDataURL(url); ok {
		if mime == "" {
			mime = fallbackMIME
		}
		return &proto.MediaRef{Data: data, MIME: mime}
	}
	return &proto.MediaRef{URL: url, MIME: fallbackMIME}
}

// mediaURL 由 MediaRef 还原 URL（data 形式拼接回 data URL），用于请求序列化
func mediaURL(m *proto.MediaRef) string {
	if m == nil {
		return ""
	}
	if m.URL != "" {
		return m.URL
	}
	if m.Data != "" {
		return "data:" + m.MIME + ";base64," + m.Data
	}
	return ""
}

// requireModel 取模型字段；为空返回 invalid_request
func requireModel(body map[string]any) (string, error) {
	model := strings.TrimSpace(asStr(body["model"]))
	if model == "" {
		return "", &proto.Error{Kind: proto.KindInvalidRequest, Code: "missing_model", Message: "缺少 model 字段", HTTPStatus: 400}
	}
	return model, nil
}

// invalidErr 构造 invalid_request 类错误（HTTP 400）
func invalidErr(code, msg string) *proto.Error {
	return &proto.Error{Kind: proto.KindInvalidRequest, Code: code, Message: msg, HTTPStatus: 400}
}

// ierrf 以格式化文案构造 invalid_request 错误
func ierrf(format string, args ...any) *proto.Error {
	return &proto.Error{Kind: proto.KindInvalidRequest, Code: "invalid_request", Message: fmt.Sprintf(format, args...), HTTPStatus: 400}
}

// unknownFields 返回 body 中不在 known 内的顶层字段（浅拷贝，保证 Unknown 不丢）
func unknownFields(body map[string]any, known map[string]bool) map[string]any {
	var out map[string]any
	for k, v := range body {
		if known[k] {
			continue
		}
		if out == nil {
			out = map[string]any{}
		}
		out[k] = v
	}
	return out
}

// shallowCopy 浅拷贝顶层 map，作为 Request.Raw 保存
func shallowCopy(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}
