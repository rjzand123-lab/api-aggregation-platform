// iFlow（心流）反代协议（protocol=iflow）。
//
// iFlow 是唯一「API Key 直填」的反代渠道：没有 OAuth 回环、没有 refresh_token，
// 也接受裸 Key 字符串（管理员从控制台复制后直接粘贴）。
//
// 上游是标准 OpenAI 兼容接口（https://apis.iflow.cn/v1/chat/completions），
// 请求体原样透传，本文件只做三件事：补 Bearer、补官方 CLI 身份头、按 stream 语义对齐。
//
// 对齐 PHP common/iflow-auth.php + common/iflow-upstream.php + common/iflow-catalog.php。
package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	// IFlowDefaultChatURL 缺省对话地址（标准 OpenAI 兼容，请求体原样透传）
	IFlowDefaultChatURL = "https://apis.iflow.cn/v1/chat/completions"
	// IFlowModelsURL 模型目录地址（该端点是否实现由上游决定，404/405 时退化静态表）
	IFlowModelsURL = "https://apis.iflow.cn/v1/models"
	// IFlowUserAgent 官方 CLI 身份 UA（上游按它识别客户端）
	IFlowUserAgent = "iFlow-Cli"
)

// iflowKeyOK Key 形状校验：8-4096 个非空白字符。
//
// 不限定前缀（不同控制台签发格式可能不同），但要挡住空串、超长，
// 以及会造成请求头注入的 CR/LF/空白。
func iflowKeyOK(key string) bool {
	if len(key) < 8 || len(key) > 4096 {
		return false
	}
	for i := 0; i < len(key); i++ {
		switch key[i] {
		case ' ', '\t', '\r', '\n', '\v', '\f':
			return false
		}
	}
	return true
}

// IFlowCredential iFlow 凭据
type IFlowCredential struct {
	APIKey      string
	ExpiresAtMs int64
}

// IFlowParseCredential 解析明文凭据；裸 Key 自动包装。
func IFlowParseCredential(plain string) *IFlowCredential {
	plain = strings.TrimSpace(plain)
	if plain == "" || len(plain) > 8192 {
		return nil
	}
	if plain[0] != '{' {
		if !iflowKeyOK(plain) {
			return nil
		}
		return &IFlowCredential{APIKey: plain}
	}
	var j map[string]any
	if err := json.Unmarshal([]byte(plain), &j); err != nil {
		return nil
	}
	key := strings.TrimSpace(firstNonEmptyStr(j, "apiKey", "api_key", "key"))
	if !iflowKeyOK(key) {
		return nil
	}
	return &IFlowCredential{
		APIKey:      key,
		ExpiresAtMs: int64(firstInt(j, "expiresAtMs", "expires_at_ms")),
	}
}

// IFlowMaskKey 日志脱敏：只保留前 4 位 + 长度，绝不输出完整 Key。
func IFlowMaskKey(key string) string {
	n := len(key)
	if n == 0 {
		return "(空)"
	}
	if n <= 4 {
		return "****（长度 " + strconv.Itoa(n) + "）"
	}
	return key[:4] + "****（长度 " + strconv.Itoa(n) + "）"
}

// iflowEndpoint 推理地址：后台配置的 base_url 优先（完整含 /chat/completions），否则用官方地址。
func iflowEndpoint(src map[string]any) string {
	base := strings.TrimRight(strings.TrimSpace(strOf(src, "base_url")), "/")
	if base != "" {
		return base
	}
	return IFlowDefaultChatURL
}

// iflowUpstreamHeaders 上游请求头（源自定义头由 mergeExtraHeaders 统一追加）
func iflowUpstreamHeaders(apiKey string, stream bool) []HeaderKV {
	accept := "application/json"
	if stream {
		accept = "text/event-stream"
	}
	return []HeaderKV{
		{"Authorization", "Bearer " + apiKey},
		{"Content-Type", "application/json"},
		{"Accept", accept},
		{"Cache-Control", "no-cache"},
		{"Accept-Encoding", "identity"},
		{"User-Agent", IFlowUserAgent},
	}
}

// iflowPrepareBody 请求体透传：只按调用方语义对齐 stream 标记，
// 其余字段（tools/temperature/…）原样保留。
//
// 已知坑（PHP 报告 3.5）：glm-* / deepseek-r1 需要注入 thinking 参数，
// 但官方字段名/取值尚未拿到可核对证据（不同版本可能是 enable_thinking /
// thinking / reasoning_effort）。按「不改请求体」实现最简版——错误字段会被上游 400。
func iflowPrepareBody(body map[string]any, stream bool) map[string]any {
	if stream {
		body["stream"] = true
	} else if _, ok := body["stream"]; ok {
		body["stream"] = false
	}
	return body
}

// IFlowAppError 识别 iFlow 的应用层错误信封。
//
// 实测：无效 Key 时上游返回 HTTP 200 + {"status":"434","msg":"Invalid apiKey..."}，
// 而不是 HTTP 401——必须按错误处理，否则会被当成正常回复。
// 返回空串表示不是错误信封。
func IFlowAppError(raw string) string {
	var j map[string]any
	if err := json.Unmarshal([]byte(raw), &j); err != nil || j == nil {
		return ""
	}
	// 有 choices / data 说明是正常响应
	if _, ok := j["choices"]; ok {
		return ""
	}
	if _, ok := j["data"]; ok {
		return ""
	}
	msg, hasMsg := j["msg"]
	if _, hasStatus := j["status"]; !hasMsg || !hasStatus {
		return ""
	}
	return "iFlow 返回错误（status=" + strOf(j, "status") + "）：" + fmt.Sprint(msg)
}

// IFlowStreamError 流式请求下的应用层错误识别。
//
// iFlow 可能回 HTTP 200 + JSON 信封（如 {"status":"434","msg":...}）。
// 返回非空字符串表示「这一帧是错误、不是 SSE」，调用方应中断并上报。
func IFlowStreamError(chunk string) string {
	head := strings.TrimLeft(chunk, " \t\r\n")
	if head == "" || head[0] != '{' {
		return ""
	}
	var j map[string]any
	msg := "上游返回非流式错误响应"
	if err := json.Unmarshal([]byte(head), &j); err == nil && j != nil {
		if v, ok := j["msg"]; ok {
			msg = fmt.Sprint(v)
		}
	}
	return "上游错误：" + msg
}

// IFlowBuildRequest 构造 iFlow 对话请求
func IFlowBuildRequest(src map[string]any, cred *IFlowCredential, body map[string]any, stream bool) (*UpstreamRequest, error) {
	if cred == nil || !iflowKeyOK(cred.APIKey) {
		return nil, fmt.Errorf("iFlow 渠道凭据不可用：缺少有效 API Key，请在后台重新填写")
	}
	if strings.TrimSpace(strOf(body, "model")) == "" {
		return nil, fmt.Errorf("缺少模型名")
	}
	raw, err := encodeJSON(iflowPrepareBody(copyMap(body), stream))
	if err != nil {
		return nil, err
	}
	headers := iflowUpstreamHeaders(cred.APIKey, stream)
	headers = mergeExtraHeaders(headers, strOf(src, "extra_headers"))
	return &UpstreamRequest{URL: iflowEndpoint(src), Headers: headers, Payload: raw}, nil
}

// IFlowCatalogModel 静态目录条目
type IFlowCatalogModel struct {
	ID        string
	Name      string
	Vision    bool
	Reasoning bool
	Note      string
}

// IFlowCatalogModels 固定模型表（iFlow 没有给 API Key 的稳定 /models 目录）
//
// 能力标注只按模型自身公开定位，不按名称臆测。
func IFlowCatalogModels() []IFlowCatalogModel {
	return []IFlowCatalogModel{
		{"iflow-rome-30ba3b", "iflow-rome-30ba3b", false, false, "iFlow 自有 Rome 模型（默认目录项，能力未实测）"},
		{"qwen3-coder-plus", "qwen3-coder-plus", false, false, "通义千问 3 编码增强版"},
		{"qwen3-max", "qwen3-max", false, true, "通义千问 3 旗舰，支持思考模式（字段待实测）"},
		{"qwen3-vl-plus", "qwen3-vl-plus", true, false, "通义千问 3 视觉增强版（图片输入）"},
		{"glm-4.6", "glm-4.6", false, true, "智谱 GLM-4.6；报告提示需注入 thinking 参数（TODO）"},
		{"deepseek-r1", "deepseek-r1", false, true, "DeepSeek R1 推理模型；报告提示需注入 thinking 参数（TODO）"},
	}
}

// IFlowProbeResult 目录探测结果
type IFlowProbeResult struct {
	OK     bool
	Models []map[string]any
	URL    string
	Error  string
	Count  int
	Source string // static / upstream
}

// iflowStaticResult 静态目录结果（source=static：明确告诉后台这不是上游权威列表）
func iflowStaticResult(note string) IFlowProbeResult {
	models := IFlowCatalogModels()
	out := make([]map[string]any, 0, len(models))
	for _, m := range models {
		out = append(out, map[string]any{
			"id": m.ID, "name": m.Name, "vision": m.Vision,
			"reasoning": m.Reasoning, "note": m.Note,
		})
	}
	return IFlowProbeResult{OK: true, Models: out, URL: IFlowModelsURL, Error: note, Count: len(out), Source: "static"}
}

// IFlowProbeModels 「从 API 获取模型」入口：不联网，只校验凭据。
//
// 仍校验凭据：Key 坏了要立刻在后台报错，而不是等转发时 401。
func IFlowProbeModels(src map[string]any, key string) IFlowProbeResult {
	base := strings.TrimSpace(strOf(src, "base_url"))
	url := IFlowDefaultChatURL
	if base != "" {
		url = base
	}
	if IFlowParseCredential(key) == nil {
		return IFlowProbeResult{
			URL: url, Source: "static", Count: 0,
			Error: "凭据无法解析：请填写 iFlow API Key（裸 Key 或 {\"apiKey\":\"...\"} JSON）",
		}
	}
	res := iflowStaticResult("")
	res.URL = url
	return res
}

// iflowUpstreamError 提取上游错误文案
func iflowUpstreamError(body string, http int) string {
	var j map[string]any
	msg := ""
	if err := json.Unmarshal([]byte(body), &j); err == nil && j != nil {
		if e, ok := j["error"].(map[string]any); ok {
			msg = strOf(e, "message")
		} else if e, ok := j["error"].(string); ok {
			msg = e
		}
		if msg == "" {
			msg = strOf(j, "message")
		}
	}
	if msg == "" {
		trim := strings.TrimSpace(body)
		if trim == "" {
			msg = "上游返回空响应"
		} else {
			msg = truncateString(trim, 200)
		}
	}
	return "iFlow 校验失败（HTTP " + strconv.Itoa(http) + "）：" + msg
}

// iflowNormalizeRemote 归一上游 data[]：只认 id，视觉只信 input_modalities（不按模型名猜）
func iflowNormalizeRemote(list []any) []map[string]any {
	out := make([]map[string]any, 0, len(list))
	for _, raw := range list {
		id := ""
		vision := false
		switch m := raw.(type) {
		case map[string]any:
			id = strings.TrimSpace(strOf(m, "id"))
			if mods, ok := m["input_modalities"].([]any); ok {
				for _, v := range mods {
					if s, ok := v.(string); ok && s == "image" {
						vision = true
					}
				}
			}
		case string:
			id = strings.TrimSpace(m)
		}
		if id == "" {
			continue
		}
		out = append(out, map[string]any{"id": id, "name": id, "vision": vision})
	}
	return out
}

// iflowRemotePayload 解析 /v1/models 响应。
//
// 实测上游错误信封是 HTTP 200 + {"status":"434","msg":"Invalid apiKey..."}，
// 因此 2xx 也必须先识别信封，否则会把坏 Key 当成成功。
// 返回 (models, errMsg, fallback)
func iflowRemotePayload(raw string) ([]map[string]any, string, bool) {
	var j map[string]any
	if err := json.Unmarshal([]byte(raw), &j); err != nil || j == nil {
		return nil, "上游 /v1/models 响应不是标准 data[]，已回退固定模型列表", true
	}
	if _, hasStatus := j["status"]; hasStatus {
		if _, hasData := j["data"]; !hasData {
			if _, hasMsg := j["msg"]; hasMsg {
				return nil, "iFlow 校验失败（status=" + strOf(j, "status") + "）：" + strOf(j, "msg"), false
			}
		}
	}
	list, ok := j["data"].([]any)
	if !ok {
		return nil, "上游 /v1/models 响应不是标准 data[]，已回退固定模型列表", true
	}
	models := iflowNormalizeRemote(list)
	if len(models) == 0 {
		return nil, "上游 /v1/models 未返回任何模型，已回退固定模型列表", true
	}
	return models, "", false
}

// IFlowRemoteModels 用给定 Key 打一次 GET /v1/models。
//
// 仅当端点不存在（404/405）或响应不是标准 data[] 时退化静态表，标 source=static；
// 401/403/5xx/网络错误一律报错——不能拿静态表掩盖无效 Key。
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
		return iflowStaticResult("上游未提供 /v1/models 端点，已回退固定模型列表")
	}
	body := string(res.Body)
	if res.HTTP < 200 || res.HTTP >= 300 {
		return IFlowProbeResult{URL: IFlowModelsURL, Source: "static", Count: 0, Error: iflowUpstreamError(body, res.HTTP)}
	}
	models, errMsg, fallback := iflowRemotePayload(body)
	if fallback {
		return iflowStaticResult(errMsg)
	}
	if errMsg != "" {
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
