// Trae 反代协议（protocol=trae）。
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

func randRead(b []byte) (int, error) { return io.ReadFull(rand.Reader, b) }

func hexEncode(b []byte) string { return hex.EncodeToString(b) }

// Trae 必需字段；缺任一即视为不可用凭据
var traeRequiredFields = []string{"token", "gateway", "appId"}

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
	// 存量凭据补 userId（2026-12-01）：扫码登录时代一直没写这个字段，
	// 已经落库的账号不该因为我们的 bug 全部重新扫码。JWT 里本来就有，
	// 解析时补一次即可；已有值不动。
	if strings.TrimSpace(strOf(j, "userId")) == "" {
		if uid := TraeUserIDFromToken(strOf(j, "token")); uid != "" {
			j["userId"] = uid
		}
	}
	// 存量凭据升级构建号（2026-12-01）：20250819 是我们自己写进默认凭据表的
	// 假版本号，上游会因此把客户端判成过旧、降级到 gemini-2.5-flash 兜底
	// （详见 trae_identity.go 的 traeDefaultVersionCode）。用户上传的凭据若带
	// 真实构建号则不动——只把我们自己写进去的那个假值换掉。
	if intOf(j, "appVersionCode") == traeLegacyVersionCode {
		j["appVersionCode"] = traeDefaultVersionCode
	}
	return j
}

// traeCredentialExpired 凭据是否已过期（无过期信息视为未过期，交由上游判定）
//
// 2026-12-11 修正：原先只看 expiresAtMs，而历史凭据里根本没有这个字段
// （旧代码读的 ExpiredAt 上游不返回）——于是「已经过期」的账号在本地永远
// 判定为「未过期」，只能等上游回 401 才发现。现在退一步读 JWT 里的 exp。
func traeCredentialExpired(cred map[string]any) bool {
	ms := traeCredExpiryMs(cred)
	return ms > 0 && ms < nowMs()
}

// TraeCredentialError 校验凭据可用性，返回可展示的中文错误（空串=可用）
// 详细决策记录已移入知识库与提交说明。
func TraeCredentialError(cred map[string]any) string {
	if traeCredentialExpired(cred) {
		if strings.TrimSpace(strOf(cred, "refreshToken")) == "" {
			return "Trae token 已过期，且凭据里没有 refreshToken 可供续期：" +
				"请在桌面端 Trae 重新登录，重新导出/上传 storage.json"
		}
		return "Trae token 已过期（自动续期失败）：请检查账号是否被风控，或重新扫码登录"
	}
	return ""
}

// traeDeviceID 该账号发往上游的 x-device-id（一台设备一个账号）
// 详细决策记录已移入知识库与提交说明。
func (a *App) traeDeviceID(cred map[string]any, accountKey ...string) string {
	key := strings.TrimSpace(strOf(cred, "userId"))
	if len(accountKey) > 0 && strings.TrimSpace(accountKey[0]) != "" {
		key = strings.TrimSpace(accountKey[0])
	}
	// ① 后台单独设置的覆盖档优先（聊天/签到/目录等所有链路统一生效）
	if key != "" {
		if ov := a.relayDeviceOverride(key); ov != nil {
			if d := traeNormalizeDeviceID(ov[0]); d != "" {
				return d
			}
		}
	}
	// ② 默认用该账号登录时生成的设备号（与登录/续期同一套）
	if d := strings.TrimSpace(strOf(cred, "deviceId")); traeCheckinDeviceValid(d) {
		return d
	}
	// ③ 老凭据没有合法设备号时按账号派生
	if key != "" {
		if d := a.relayDeviceTrae(key); d != "" {
			return d
		}
	}
	return strings.TrimSpace(strOf(cred, "deviceId"))
}

// traeEffortLevel 本站四档 → Trae 线上档位；nil 表示不设置
// 详细决策记录已移入知识库与提交说明。
func traeEffortLevel(effort string) *string {
	e := strings.ToLower(strings.TrimSpace(effort))
	if e == "" {
		return nil
	}
	m := map[string]string{
		// 本站四档
		"off": "light", "low": "light", "high": "high", "max": "extra_high",
		// 线上值直通（客户端可能已经用了上游词表）
		"light": "light", "extra_high": "extra_high",
		// 各家方言归一
		"none": "light", "minimal": "light", "min": "light", "minimum": "light",
		"medium": "high", "mid": "high", "normal": "high", "standard": "high",
		"xhigh": "extra_high", "maximum": "extra_high", "high_plus": "extra_high",
	}
	if v, ok := m[e]; ok {
		return &v
	}
	return nil
}

// TraeUserIDFromToken 从 JWT 的 data.id 取用户标识
// 详细决策记录已移入知识库与提交说明。
func TraeUserIDFromToken(token string) string {
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) < 2 {
		return ""
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var claims map[string]any
	if json.Unmarshal(raw, &claims) != nil {
		return ""
	}
	data, ok := claims["data"].(map[string]any)
	if !ok {
		return ""
	}
	return strings.TrimSpace(strOf(data, "id"))
}

// ---- 合并自 trae_part2.go ----

// 本文件由 trae.go 按职责拆分而来（原文件超 200 行硬上限）。

// traeEffortResolve 结合模型声明的档位解析最终要发给上游的档位。
// 解析（traeEffortDeclared）与决策（traeEffortPick）分开，是为了让决策能脱离
// 数据库单测——声明来自 model_meta，单测不该为此起一个真库。
func (a *App) traeEffortResolve(src map[string]any, upstreamModel, function string, requested *string) *string {
	available, def := traeEffortDeclared(a.traeModelEffortJSON(src, upstreamModel), function)
	return traeEffortPick(available, def, requested, a.traePreferLightEffort())
}

// traeEffortDeclared 从模型声明的 JSON 里取出可用档位与默认档。
//
// by_function 优先于顶层 options：同一个模型在不同槽位（如 solo_agent）声明的
// 能力不同，顶层 options 是兜底，只有该函数没声明时才用。
func traeEffortDeclared(declaredJSON, function string) ([]string, *string) {
	if declaredJSON == "" {
		return nil, nil
	}
	var available []string
	var def *string
	var declared struct {
		Options    []any                      `json:"options"`
		Default    string                     `json:"default"`
		ByFunction map[string]json.RawMessage `json:"by_function"`
	}
	if json.Unmarshal([]byte(declaredJSON), &declared) != nil {
		return nil, nil
	}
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
	return available, def
}

// traeEffortPick 纯函数：给定模型声明的可用档位 + 客户端请求，算出最终档位。
// available 为空表示模型没有档位声明，此时回退静态映射（改造前行为）。
func traeEffortPick(available []string, def, requested *string, preferLight bool) *string {
	if v, ok := traeForcedLight(requested, available, preferLight); ok {
		return &v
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

// ---- 合并自 trae_part3.go ----

// 本文件由 trae.go 按职责拆分而来（原文件超 200 行硬上限）。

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
		if role == "developer" {
			mm["role"] = "system"
			role = "system"
		}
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

// ---- 合并自 trae_part4.go ----

// Trae 请求构造：凭据校验 → 槽位判定 → 上下文预算 → payload 组装 → 请求头。
//
// 本文件由 trae.go 按职责拆分而来；设备号（x-device-id）派生原先也在这里，
// 已按职责拆到 relaydevice_trae.go——它被主链路、签到换号、后台换设备三处复用，
// 与「构造一条 Trae 请求」不是同一件事。

// TraeBuildRequest 构造 Trae 请求
func (a *App) TraeBuildRequest(src map[string]any, cred map[string]any, body map[string]any, stream bool) (*UpstreamRequest, error) {
	if msg := TraeCredentialError(cred); msg != "" {
		return nil, fmt.Errorf("%s", msg)
	}
	model := strings.TrimSpace(strOf(body, "model"))
	if model == "" {
		return nil, fmt.Errorf("缺少模型名")
	}

	// 上下文：这里不再裁剪。真超限由上游报 4026，failover 当场裁一次重试
	// （2026-12-15，见 ctxtrim_retry.go）；提前按字符预算猜没有任何依据。
	msgs, _ := body["messages"].([]any)

	appVersion := traeVersionCodeOf(cred)
	function := strings.TrimSpace(strOf(cred, "function"))
	// 官方插件按模型归属的 function 调用，不再把所有模型固定丢进一个槽位。
	if function == "" || !traeIsChatCallableFunction(function) {
		function = traeDefaultFunction
	}
	if owned := a.traeModelFunctions(cred, model); len(owned) > 0 {
		if preferred := traePreferredFunction(owned); preferred != "" {
			function = preferred
		}
	}

	payload := map[string]any{
		// appId 走 traeAppIDFor：设置项优先，其次凭据，最后内置默认值。
		// 不能直接用 cred["appId"]——老凭据里存的是已注销的 "nokmjkon"，
		// 上游会对它回 code 2001（详见 traevault_part2.go 的 traeDefaultAppID）。
		"app_id":           traeAppIDFor(a, cred),
		"app_version_code": appVersion,
		"function":         function,
		// 选模型靠**顶层 config_name**，不是 model_name（2026-12-11 实测纠正）
		// 详细决策记录已移入知识库与提交说明。
		"model":       model,
		"config_name": model,
		"messages":    traeMessages(msgs),
		"stream":      true, // 上游恒为 SSE，非流式由 stream 层聚合
	}
	// 官方 SOLO 请求始终带独立 session_id；企业版也复用同一口径。
	if s := strings.TrimSpace(strOf(body, "session_id")); s != "" {
		payload["session_id"] = s
	} else {
		payload["session_id"] = QoderUUID4()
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
	if v, ok := body["reasoning_effort"].(string); ok && strings.TrimSpace(v) != "" {
		requested = &v
	} else if v, ok := body["reasoning"].(string); ok && strings.TrimSpace(v) != "" {
		requested = &v
	}
	// 统一意图兜底（2026-11-30）：客户端常用 thinking/enable_thinking 表达「要思考」，
	// 而 Trae 私有协议只认档位字段。
	// 档位按 low 解析（2026-12-15）：声明里有 light 就取 light，写死 high 会让
	// 「要思考但没指定强度」的请求一律用最高档，与用户要的最低档不符。
	if requested == nil {
		if it := ParseClientIntent(body); it.Want == ThinkOn {
			lvl := "low"
			requested = &lvl
		}
	}
	// 传**归一化后**的 function，不是凭据原值（2026-12-11 修正）：
	// 上面已把空值/非法槽位改写成 traeDefaultFunction，而档位声明是按
	// by_function 分组的。拿凭据原值去查，会漏掉归一化后那个槽位的声明，
	// 于是明明声明了 high/extra_high，却被当成「无声明」走静态映射。
	effort := a.traeEffortResolve(src, model, function, requested)
	if effort != nil {
		// 官方插件把档位放请求体顶层 reasoning_effort（2026-12-11 核对）；
		// custom_model.reasoning_effort_level 仍保留作兼容，两处同值。
		payload["reasoning_effort"] = *effort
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
	// 身份头对齐官方 SOLO 请求：UA、插件渠道、app 版本与每次调用独立追踪 ID。
	versionCode := Itoa(traeVersionCodeOf(cred))
	traceID := randomHex(32)
	uid := strings.TrimSpace(strOf(cred, "userId"))
	if uid == "" {
		uid = strings.TrimSpace(strOf(src, "userId"))
	}
	headers := []HeaderKV{
		{"Content-Type", "application/json"},
		{"Authorization", "Cloud-IDE-JWT " + token},
		{"x-ide-token", token},
		{"X-Cloudide-Token", token},
		{"x-uid", uid},
		{"x-request-id", traceID},
		{"x-trae-request-id", traceID},
		{"Accept", "text/event-stream"},
		{"User-Agent", "Trae/" + versionCode},
		{"x-app-id", traeAppIDFor(a, cred)},
		{"x-app-version-code", versionCode},
		{"x-ide-version-code", versionCode},
		{"x-ide-version-type", "stable"},
		{"x-plugin-channel", "icube-ai"},
		{"request-traffic-type", "prod"},
		{"x-custom-trace-id", traceID},
		{"x-flow-traceparent", "04-" + traceID + "-" + traceID[:16] + "-01"},
	}
	// 设备参数：每账号一套（设备号/机器码/类型/品牌/CPU/系统/版本），
	// 与目录/额度/倍率/签到共用 traeIdentityHeaders，保证同一账号同一台设备。
	headers = append(headers, a.traeIdentityHeaders(cred)...)
	headers = mergeExtraHeaders(headers, strOf(src, "extra_headers"))
	return &UpstreamRequest{URL: endpoint, Headers: headers, Payload: raw}, nil
}

// ---- 合并自 trae_part5.go ----

// 本文件由 trae.go 按职责拆分而来（原文件超 200 行硬上限）。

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
	// 保护所有 system 消息（不论位置），与 contexttrim_calc.go 的 scanMsgStats
	// 口径统一。旧实现只认 messages[0]，导致 agent 请求里的非首条 system（session-reminder、
	// AGENTS.md 注入、工具约束等行为规则）一旦触发裁剪就全部丢失，模型立刻失去规则约束。
	system := make([]any, 0, 4)
	rest := make([]any, 0, len(messages))
	for _, m := range messages {
		if mm, ok := m.(map[string]any); ok {
			if role, _ := mm["role"].(string); role == "system" {
				system = append(system, m)
				continue
			}
		}
		rest = append(rest, m)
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
	return dropOrphanToolMessages(out)
}

// dropOrphanToolMessages 裁掉中间历史后，tool 消息可能失去对应的 assistant.tool_calls。
// 上游会 400（tool_call_id not found）或模型无法把工具结果对应到调用。这里扫描输出，
// 丢弃没有匹配 tool_calls 的孤儿 tool 消息。
func dropOrphanToolMessages(msgs []any) []any {
	if len(msgs) == 0 {
		return msgs
	}
	known := map[string]bool{}
	for _, m := range msgs {
		mm, ok := m.(map[string]any)
		if !ok {
			continue
		}
		if role, _ := mm["role"].(string); role != "assistant" {
			continue
		}
		if tcs, ok := mm["tool_calls"].([]any); ok {
			for _, tc := range tcs {
				if tcm, ok := tc.(map[string]any); ok {
					if id := strOf(tcm, "id"); id != "" {
						known[id] = true
					}
				}
			}
		}
	}
	out := msgs[:0]
	changed := false
	for _, m := range msgs {
		mm, ok := m.(map[string]any)
		if ok {
			if role, _ := mm["role"].(string); role == "tool" {
				if id := strOf(mm, "tool_call_id"); id != "" && !known[id] {
					changed = true
					continue
				}
			}
		}
		out = append(out, m)
	}
	if !changed {
		return msgs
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

// randomHex 生成 n 个十六进制字符的随机串。
//
// 熵源失败时 panic，不返回全 0 或任何可预测串。旧实现失败时返回 n 个 "0"：

// 上游返回的 chatcmpl / toolu / session id 会全部撞成同一个值，且看起来合法。
// 与 install_part2.go、httpsrv/session.go 同一口径：fail-closed，由请求层
// 的 panic 兜底转 500，而不是把可预测值当成功返回。
func randomHex(n int) string {
	b := make([]byte, (n+1)/2)
	if _, err := randRead(b); err != nil {
		panic("crypto/rand 不可用（生成随机串失败）：" + err.Error())
	}
	s := hexEncode(b)
	if len(s) > n {
		return s[:n]
	}
	return s
}
