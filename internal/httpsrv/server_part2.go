// 本文件由 server.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"aiapigo/internal/app"
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

// handleV1 /v1 入口
func (s *Server) handleV1(w http.ResponseWriter, r *http.Request) {
	// CORS：与 PHP cors_headers() 一致
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, x-api-key, anthropic-version")
	h.Set("Access-Control-Allow-Methods", "POST, GET, OPTIONS")
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	route := strings.ToLower("/" + strings.Trim(strings.TrimPrefix(r.URL.Path, "/v1"), "/"))
	if route == "/" {
		route = "/" + strings.ToLower(strings.Trim(r.URL.Query().Get("route"), "/"))
		if route == "/" {
			route = "/"
		}
	}

	// 鉴权
	key := app.ExtractClientKey(r.Header.Get("Authorization"), r.Header.Get("x-api-key"))
	client := s.App.AuthBearer(key)
	if client == nil {
		clientAPIError(w, "无效的 API 密钥：请在 Authorization 头使用 Bearer 格式，或在 x-api-key 头中携带密钥", 401, "invalid_api_key")
		return
	}

	switch route {
	case "/models":
		s.handleModels(w, r, client)
		return
	case "/user/balance":
		s.handleBalance(w, r, client)
		return
	case "/user/quota":
		// 额外额度包查询（新增独立接口，不改 balance 的 DeepSeek 形状）
		s.handleUserQuota(w, r, client)
		return
	case "/chat/completions":
		s.handleChat(w, r, client, false)
		return
	case "/responses":
		s.handleChat(w, r, client, true)
		return
	case "/messages":
		s.handleAnthropicMessages(w, r, client)
		return
	case "/messages/count_tokens":
		s.handleCountTokens(w, r, client)
		return
	}
	clientAPIError(w, "接口不存在: "+route, 404, "not_found")
}

// handleModels /v1/models
func (s *Server) handleModels(w http.ResponseWriter, r *http.Request, c *app.Client) {
	prefer := "chat"
	if strings.EqualFold(strOf(c.Key, "prefer"), "coding") {
		prefer = "coding"
	}
	rows := s.App.ModelsList(c.KeyType, c.UserID, &c.EffectiveTierMask, prefer)
	// 诊断：源数量与模型数量同时暴露（排查「列表比 PHP 少」时第一眼就能定位）
	h := w.Header()
	h.Set("X-Sources", itoa(len(s.App.SourcesForUser(c.UserID))))
	h.Set("X-Models", itoa(len(rows)))
	writeJSON(w, 200, map[string]any{"object": "list", "data": rows})
}

// handleBalance /v1/user/balance（DeepSeek 兼容形状）
func (s *Server) handleBalance(w http.ResponseWriter, r *http.Request, c *app.Client) {
	writeJSON(w, 200, s.App.BalanceAPIPayload(c))
}

func (s *Server) handleCountTokens(w http.ResponseWriter, r *http.Request, c *app.Client) {
	body, err := decodeJSONBody(r)
	if err != nil {
		clientAPIError(w, "请求体必须是合法的 JSON", 400, "invalid_request_error")
		return
	}
	writeJSON(w, 200, app.AnthropicCountTokensResponse(body))
}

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
	Code    int    `json:"code"`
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
		Error: errorBody{Message: msg, Type: typ, Code: code},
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
