// Trae 反代协议（protocol=trae）。
//
// 上游是 Trae 客户端私有协议，不是 OpenAI /chat/completions：
//
//	POST {gateway}/api/agent/v3/llm_utils_chat
//	Authorization: Cloud-IDE-JWT <token>  +  x-ide-token: <token>
//	请求体 {app_id, app_version_code, function, model_name, messages, stream:true, ...}
//
// 响应恒为 HTTP 200 + SSE 事件流（event: output / token_usage / error / done）。
//
// 对齐 PHP common/trae-{upstream,auth,messages,effort}.php。以下每条都来自实测：
//   - assistant.tool_calls 内字段名必须是 function_call（OpenAI 的 function 会让上游报
//     "ToolCall read field 4 'FunctionCall' error: required field Name is not set"）
//   - messages[].content 必须是内容块数组，字符串会被 400
//   - assistant 的 reasoning_content 上游不认，须剔除
//   - tools[].function.parameters 必须是 JSON 字符串（对象会被 400）
//   - custom_model.config_source 必须是数字 1（字符串会被静默降级）
//   - 档位只认 light / high / extra_high，其它值静默忽略（不报错只是没效果）
//   - token 是 JWT，过期后**不能自动续期**，必须回桌面端重新登录
package app

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func randRead(b []byte) (int, error) { return io.ReadFull(rand.Reader, b) }

func hexEncode(b []byte) string { return hex.EncodeToString(b) }

// Trae 必需字段；缺任一即视为不可用凭据
var traeRequiredFields = []string{"token", "gateway", "appId"}

// Trae 允许的网关主机（防被篡改的凭据把网关指向内网）
var traeAllowedGateways = []string{
	"trae-api-cn.mchost.guru", // CN 推理网关（chat + 倍率注册表）
	"api.trae.cn",             // CN 账号网关（额度/积分/签到/模型列表）
	"solo.trae.cn",            // CN remote 平面（dsh-connect-trae 的 REGION_GATEWAYS.cn.remote）
	"coresg-normal.trae.ai",   // 国际版推理网关（REGION_GATEWAYS.ai.chat / .remote）
	"growsg-normal.trae.ai",   // 国际版账号网关（REGION_GATEWAYS.ai.pay）
}

// TraeParseCredential 解析凭据 JSON
func TraeParseCredential(plain string) map[string]any {
	var j map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(plain)), &j); err != nil {
		return nil
	}
	for _, f := range traeRequiredFields {
		if strings.TrimSpace(strOf(j, f)) == "" {
			return nil
		}
	}
	return j
}

// traeCredentialExpired 凭据是否已过期（无 exp 视为未过期，交由上游判定）
func traeCredentialExpired(cred map[string]any) bool {
	ms := int64(intOf(cred, "expiresAtMs"))
	if ms <= 0 {
		// 兼容 float 形态
		ms = int64(floatOf(cred, "expiresAtMs"))
	}
	return ms > 0 && ms < nowMs()
}

// TraeCredentialError 校验凭据可用性，返回可展示的中文错误（空串=可用）
func TraeCredentialError(cred map[string]any) string {
	if traeCredentialExpired(cred) {
		return "Trae token 已过期（JWT exp 已过），且官方不提供自动续期：请" +
			"在桌面端 Trae 重新登录，重新导出/上传 storage.json"
	}
	return ""
}

// traeDeviceID 该账号发往上游的 x-device-id（一台设备一个账号）
//
// 不用凭据里原样的 deviceId：多个账号常从同一台桌面机导出，实测两个账号的
// deviceId 完全相同（3845421931986395），上游看到的就是「一台设备反复换号」。
func (a *App) traeDeviceID(cred map[string]any) string {
	// relayDeviceTrae 见 relay_device.go
	if d := a.relayDeviceTrae(strOf(cred, "userId")); d != "" {
		return d
	}
	return strings.TrimSpace(strOf(cred, "deviceId"))
}

// traeGatewayAllowed 凭据里的网关是否落在允许主机清单内
func traeGatewayAllowed(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return false
	}
	return traeHostAllowed(host)
}

// traeHostAllowed 主机名是否在白名单内（已解析出的 host 直接判定）
func traeHostAllowed(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" {
		return false
	}
	for _, ok := range traeAllowedGateways {
		if host == ok || strings.HasSuffix(host, "."+ok) {
			return true
		}
	}
	return false
}

// TraeChatEndpoint 推理端点（gateway 来自凭据，经主机白名单校验）
func TraeChatEndpoint(cred map[string]any) (string, error) {
	g := strings.TrimRight(strings.TrimSpace(strOf(cred, "gateway")), "/")
	if !traeGatewayAllowed(g) {
		return "", fmt.Errorf("Trae 凭据里的 gateway 不是官方域名，已拒绝（安全策略）")
	}
	return g + "/api/agent/v3/llm_utils_chat", nil
}

// traeEffortLevel 通用档位 → Trae 线上档位；nil 表示不设置
func traeEffortLevel(effort string) *string {
	e := strings.ToLower(strings.TrimSpace(effort))
	if e == "" {
		return nil
	}
	m := map[string]string{
		"light": "light", "high": "high", "extra_high": "extra_high",
		"minimal": "light", "low": "light", "medium": "high",
		"xhigh": "extra_high", "max": "extra_high", "high_plus": "extra_high",
	}
	if v, ok := m[e]; ok {
		return &v
	}
	return nil
}

// traeEffortResolve 结合模型声明的档位解析最终要发给上游的档位
func (a *App) traeEffortResolve(src map[string]any, upstreamModel, function string, requested *string) *string {
	declaredJSON := a.traeModelEffortJSON(src, upstreamModel)

	var available []string
	var def *string
	if declaredJSON != "" {
		var declared struct {
			Options    []any                      `json:"options"`
			Default    string                     `json:"default"`
			ByFunction map[string]json.RawMessage `json:"by_function"`
		}
		if json.Unmarshal([]byte(declaredJSON), &declared) == nil {
			fn := strings.TrimSpace(function)
			if fn != "" {
				if raw, ok := declared.ByFunction[fn]; ok {
					var cfg struct {
						SupportThinking bool   `json:"support_thinking"`
						Options         []any  `json:"options"`
						DefaultLevel    string `json:"default_level"`
					}
					if json.Unmarshal(raw, &cfg) == nil && cfg.SupportThinking {
						available = toStringJP(cfg.Options)
						if cfg.DefaultLevel != "" {
							d := cfg.DefaultLevel
							def = &d
						}
					}
				}
			}
			if len(available) == 0 {
				available = toStringJP(declared.Options)
			}
			if def == nil && declared.Default != "" {
				d := declared.Default
				def = &d
			}
		}
	}

	// 未声明：回退静态映射，等同于改造前行为
	if len(available) == 0 {
		if requested == nil {
			return nil
		}
		return traeEffortLevel(*requested)
	}

	contains := func(list []string, v string) bool {
		for _, x := range list {
			if x == v {
				return true
			}
		}
		return false
	}

	// 客户端没指定：用声明的默认档；默认不可用则取最低档
	if requested == nil || strings.TrimSpace(*requested) == "" {
		if def != nil && contains(available, *def) {
			return def
		}
		v := available[0]
		return &v
	}

	canon := strings.ToLower(strings.TrimSpace(*requested))
	prefs := map[string][]string{
		"low": {"light", "low"}, "minimal": {"light", "low"}, "min": {"light", "low"},
		"medium": {"high", "medium"}, "high": {"high", "medium"},
		"xhigh": {"extra_high", "xhigh", "high"}, "max": {"extra_high", "xhigh", "high"},
		"maximum": {"extra_high", "xhigh", "high"},
		"none":    {"light"}, "off": {"light"},
		"light": {"light"}, "extra_high": {"extra_high"},
	}
	pref := prefs[canon]
	if pref == nil {
		if mapped := traeEffortLevel(canon); mapped != nil {
			pref = []string{*mapped}
		}
	}
	if pref != nil {
		for _, p := range pref {
			if contains(available, p) {
				v := p
				return &v
			}
		}
	}
	// 完全无法识别：回到声明默认档（比按高低瞎猜更可预测）
	if canon == "" || pref == nil {
		if def != nil && contains(available, *def) {
			return def
		}
		v := available[0]
		return &v
	}
	// 偏好全不命中：按原生档位高低取最接近的
	order := map[string]int{"light": 0, "low": 0, "medium": 1, "high": 1, "extra_high": 2, "xhigh": 2}
	wantRank := map[string]int{
		"low": 0, "minimal": 0, "min": 0, "none": 0, "off": 0,
		"medium": 1, "high": 1, "xhigh": 2, "max": 2, "maximum": 2,
	}
	best := available[0]
	bestDiff := 1 << 30
	wr := wantRank[canon]
	for _, av := range available {
		d := order[av] - wr
		if d < 0 {
			d = -d
		}
		if d < bestDiff {
			bestDiff = d
			best = av
		}
	}
	return &best
}

// traeModelEffortJSON 读取当前模型的思考档位声明
//
// model_meta 按「目录写法」存，而这里拿到的是已映射后的上游名，
// 因此同时用上游名与反查 model_map 得到的目录名各查一次。
func (a *App) traeModelEffortJSON(src map[string]any, upstreamModel string) string {
	sid := intOf(src, "id")
	if sid <= 0 || upstreamModel == "" {
		return ""
	}
	candidates := []string{upstreamModel}
	modelMap := jsonMap(strOf(src, "model_map"))
	for alias, up := range modelMap {
		if up == upstreamModel {
			candidates = append(candidates, alias)
		}
	}
	if len(candidates) == 0 {
		return ""
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(candidates)), ",")
	args := make([]any, 0, len(candidates)+1)
	args = append(args, sid)
	for _, c := range candidates {
		args = append(args, c)
	}
	row, err := a.DB.QueryRow(
		"SELECT effort_json FROM model_meta WHERE source_id = ? AND model_id IN ("+placeholders+
			") AND effort_json IS NOT NULL AND effort_json <> '' LIMIT 1", args...)
	if err != nil || row == nil {
		return ""
	}
	return strOf(row, "effort_json")
}

// traeToolParameters tool.parameters → Trae 要求的 JSON 字符串（空 schema 一律 "{}"）
func traeToolParameters(p any) string {
	if s, ok := p.(string); ok {
		if strings.TrimSpace(s) == "" {
			return "{}"
		}
		return s
	}
	m, ok := p.(map[string]any)
	if !ok || len(m) == 0 {
		return "{}"
	}
	b, err := json.Marshal(m)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// traeMessages OpenAI chat messages → Trae messages
func traeMessages(messages []any) []any {
	out := make([]any, 0, len(messages))
	for _, raw := range messages {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		role, _ := m["role"].(string)
		mm := copyMap(m)
		if role == "assistant" {
			hasContent := false
			if c, ok := mm["content"]; ok && c != nil {
				if s, ok := c.(string); ok {
					hasContent = s != ""
				} else {
					hasContent = true
				}
			}
			_, hasTools := mm["tool_calls"]
			if !hasContent && !hasTools {
				continue
			}
			delete(mm, "reasoning_content") // 上游不认这个字段
		}
		// tool_calls 内字段名必须是 function_call
		if tcs, ok := mm["tool_calls"].([]any); ok && len(tcs) > 0 {
			calls := make([]any, 0, len(tcs))
			for _, tc := range tcs {
				cm, ok := tc.(map[string]any)
				if !ok {
					continue
				}
				var fn map[string]any
				if v, ok := cm["function"].(map[string]any); ok {
					fn = v
				} else if v, ok := cm["function_call"].(map[string]any); ok {
					fn = v
				}
				if fn == nil {
					continue
				}
				call := copyMap(cm)
				delete(call, "function")
				delete(call, "function_call")
				call["function_call"] = map[string]any{
					"name":      strOf(fn, "name"),
					"arguments": strOf(fn, "arguments"),
				}
				calls = append(calls, call)
			}
			mm["tool_calls"] = calls
		}
		// content 必须是内容块数组
		switch c := mm["content"].(type) {
		case string:
			if c == "" {
				mm["content"] = []any{}
			} else {
				mm["content"] = []any{map[string]any{"type": "text", "text": c}}
			}
		case nil:
			if role == "assistant" {
				mm["content"] = []any{}
			}
		}
		out = append(out, mm)
	}
	return out
}

// TraeBuildRequest 构造 Trae 请求
func (a *App) TraeBuildRequest(src map[string]any, cred map[string]any, body map[string]any, stream bool) (*UpstreamRequest, error) {
	if msg := TraeCredentialError(cred); msg != "" {
		return nil, fmt.Errorf("%s", msg)
	}
	model := strings.TrimSpace(strOf(body, "model"))
	if model == "" {
		return nil, fmt.Errorf("缺少模型名")
	}

	// 上下文预算：超出上游窗口会把整条请求打成 4026「上下文超限」
	msgs, _ := body["messages"].([]any)
	msgs = TraeTrimMessages(msgs, intOf(src, "context_budget_chars"))

	appVersion := intOf(cred, "appVersionCode")
	if appVersion == 0 {
		appVersion = 1238630385922
	}
	function := strings.TrimSpace(strOf(cred, "function"))
	if function == "" {
		function = "solo_agent"
	}

	payload := map[string]any{
		"app_id":           strOf(cred, "appId"),
		"app_version_code": appVersion,
		"function":         function,
		"model_name":       model,
		"messages":         traeMessages(msgs),
		"stream":           true, // 上游恒为 SSE，非流式由 stream 层聚合
	}
	if mt := intOf(body, "max_tokens"); mt > 0 {
		payload["max_tokens"] = mt
	}

	// tools：parameters 必须是 JSON 字符串
	if tools, ok := body["tools"].([]any); ok && len(tools) > 0 {
		out := make([]any, 0, len(tools))
		for _, t := range tools {
			tm, ok := t.(map[string]any)
			if !ok {
				continue
			}
			fn, ok := tm["function"].(map[string]any)
			if ok {
				if _, has := fn["parameters"]; has {
					fn["parameters"] = traeToolParameters(fn["parameters"])
				}
				tm["function"] = fn
			}
			out = append(out, tm)
		}
		payload["tools"] = out
		if tc, ok := body["tool_choice"].(string); ok && tc != "" {
			payload["tool_choice"] = tc
		}
	}

	// 思考档位：挂在 custom_model 里，config_source 必须是数字 1
	var requested *string
	if v, ok := body["reasoning_effort"].(string); ok {
		requested = &v
	} else if v, ok := body["reasoning"].(string); ok {
		requested = &v
	}
	effort := a.traeEffortResolve(src, model, strOf(cred, "function"), requested)
	if effort != nil {
		payload["custom_model"] = map[string]any{
			"provider":                    "",
			"is_preset":                   true,
			"config_name":                 model,
			"config_source":               1, // 必须是数字 1（字符串会被静默降级）
			"model_name":                  model,
			"display_model_name":          model,
			"use_remote_service":          true,
			"multimodal":                  false,
			"reasoning_effort_level":      *effort,
			"prompt_max_tokens":           nil,
			"toolcall_history_max_tokens": nil,
			"extra_config":                nil,
			"persist_meta":                nil,
		}
	}

	raw, err := encodeJSON(payload)
	if err != nil {
		return nil, err
	}
	endpoint, err := TraeChatEndpoint(cred)
	if err != nil {
		return nil, err
	}
	token := strOf(cred, "token")
	// User-Agent 必须显式设置：Go 的默认 UA "Go-http-client/1.1" 会被 Trae 上游
	// 识别为非官方客户端并返回 event:error(code 4011)，而 PHP cURL 默认不发 UA
	// 所以一直正常。用空 UA 与官方 UA 都实测可用，这里取空值以最贴近 cURL 行为。
	headers := []HeaderKV{
		{"Content-Type", "application/json"},
		{"Authorization", "Cloud-IDE-JWT " + token},
		{"x-ide-token", token},
		{"Accept", "text/event-stream"},
		{"User-Agent", ""},
	}
	// 设备号：按 userId 派生，覆盖凭据原值
	if dev := a.traeDeviceID(cred); dev != "" {
		headers = append(headers, HeaderKV{"x-device-id", dev})
	}
	headers = mergeExtraHeaders(headers, strOf(src, "extra_headers"))
	return &UpstreamRequest{URL: endpoint, Headers: headers, Payload: raw}, nil
}

// relayDeviceTrae Trae 设备号：16 位纯数字
func (a *App) relayDeviceTrae(accountKey string) string {
	hexStr := a.relayDeviceDigest("trae", accountKey)
	if hexStr == "" {
		return ""
	}
	digits := make([]byte, 0, len(hexStr))
	for i := 0; i < len(hexStr); i++ {
		c := hexStr[i]
		if c >= '0' && c <= '9' {
			digits = append(digits, c)
		}
	}
	if len(digits) == 0 {
		return ""
	}
	for len(digits) < 16 {
		digits = append(digits, digits...)
	}
	return string(digits[:16])
}

// TraeTrimMessages 上下文裁剪（超出上游窗口会打成 4026）
//
// 与 PHP common/trae-trim.php 语义一致：budget<=0 不裁剪；超预算时保留
// 首条 system 与最近的消息，从最旧的非 system 消息开始丢。
func TraeTrimMessages(messages []any, budgetChars int) []any {
	if budgetChars <= 0 || len(messages) == 0 {
		return messages
	}
	total := 0
	for _, m := range messages {
		total += messageChars(m)
	}
	if total <= budgetChars {
		return messages
	}
	// 保留首条 system（若有），其余从尾部往前保留直到预算
	var system []any
	rest := messages
	if len(messages) > 0 {
		if m, ok := messages[0].(map[string]any); ok {
			if role, _ := m["role"].(string); role == "system" {
				system = messages[:1]
				rest = messages[1:]
			}
		}
	}
	keptRev := make([]any, 0, len(rest))
	used := 0
	for _, m := range system {
		used += messageChars(m)
	}
	// 始终保留最新一条（即使它自己就超预算）——否则用户当前的问题会被裁掉，
	// 表现为「模型答非所问」，比 4026 更难排查。
	for i := len(rest) - 1; i >= 0; i-- {
		c := messageChars(rest[i])
		if i < len(rest)-1 && used+c > budgetChars {
			break
		}
		used += c
		keptRev = append(keptRev, rest[i])
	}
	out := make([]any, 0, len(system)+len(keptRev))
	out = append(out, system...)
	for i := len(keptRev) - 1; i >= 0; i-- {
		out = append(out, keptRev[i])
	}
	return out
}

// messageChars 单条消息的字符数估算
func messageChars(m any) int {
	mm, ok := m.(map[string]any)
	if !ok {
		return 0
	}
	n := 0
	if s, ok := mm["content"].(string); ok {
		n += len(s)
	} else if arr, ok := mm["content"].([]any); ok {
		for _, b := range arr {
			if bm, ok := b.(map[string]any); ok {
				if t, ok := bm["text"].(string); ok {
					n += len(t)
				}
			}
		}
	}
	if tcs, ok := mm["tool_calls"].([]any); ok {
		for _, tc := range tcs {
			if tcm, ok := tc.(map[string]any); ok {
				n += len(strOf(tcm, "id")) + 64
			}
		}
	}
	return n + 16
}

func toStringJP(vals []any) []string {
	out := make([]string, 0, len(vals))
	for _, v := range vals {
		if s, ok := v.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

// NowMs 当前毫秒时间戳（跨包使用）
func NowMs() int64 { return nowMs() }

func nowMs() int64 {
	return time.Now().UnixMilli()
}

var _ = strconv.Itoa

// randomHex 生成 n 个十六进制字符的随机串
func randomHex(n int) string {
	b := make([]byte, (n+1)/2)
	if _, err := randRead(b); err != nil {
		return strings.Repeat("0", n)
	}
	s := hexEncode(b)
	if len(s) > n {
		return s[:n]
	}
	return s
}
