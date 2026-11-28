// HTTP 响应与 JSON 工具：错误体结构、writeJSON、请求体解码、类型转换。
//
// 从 server_part2.go 拆出（拆完后该文件 209 行，超 200 行目标线；
// 且这一组是纯工具，与「/v1 路由分派与鉴权」职责不同）。
//
// 错误体用结构体而非 map：Go 的 json.Marshal 对 map 按键名字母序输出，
// 而 PHP 保持定义顺序。用 map 会让响应变成 code/message/type，
// 与 PHP 的 message/type/code 字节不同（语义等价，但字节对拍会失败，
// 且严格依赖键序的客户端会出问题）。结构体字段按声明顺序序列化。
package httpsrv

import (
	"encoding/json"
	"io"
	"net/http"
)

// ---------------------------------------------------------------- 工具

// 错误响应体（OpenAI 兼容形状）
//
// 用结构体而非 map：Go 的 json.Marshal 对 map 按键名字母序输出，
// 而 PHP 保持定义顺序。用 map 会让响应变成 code/message/type，
// 与 PHP 的 message/type/code 字节不同（语义等价，但字节对拍会失败，
// 且严格依赖键序的客户端会出问题）。结构体字段按声明顺序序列化，与 PHP 一致。
type errorBody struct {
	Message string `json:"message"`
	Type    string `json:"type"`
	// Code 统一为字符串。
	//
	// 改造前这里是 int，而 Trae/Qoder 的错误信封里 code 是字符串
	// （"trae_upstream" / "qoder_upstream"）——同一个 JSON 字段两种类型，
	// 严格客户端（Go 结构体、TS 类型校验）反序列化会直接失败。
	// 字符串能同时承载 HTTP 码（"502"）与业务码（"context_length_exceeded"），
	// 且与 OpenAI 官方错误体的 code 类型一致。
	Code string `json:"code"`
}

type errorResponse struct {
	Error errorBody `json:"error"`
}

// writeJSON 输出 JSON 响应
func writeJSON(w http.ResponseWriter, code int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		http.Error(w, `{"error":{"message":"内部错误","type":"internal_server_error"}}`, 500)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	w.Write(b)
}

// clientAPIError 客户端错误响应（OpenAI 兼容形状）
//
// 键序与 PHP client_api_error 一致：message → type → code
func clientAPIError(w http.ResponseWriter, msg string, code int, typ string) {
	writeJSON(w, code, errorResponse{
		Error: errorBody{Message: msg, Type: typ, Code: itoa(code)},
	})
}

func decodeJSONBody(r *http.Request) (map[string]any, error) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 64<<20))
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	return m, nil
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

func strOf(m map[string]any, k string) string {
	v, ok := m[k]
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}