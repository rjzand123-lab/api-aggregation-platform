// 上游业务错误码的提取与归一（客户端可见错误码的来源）。
//
// ## 为什么需要这一层
//
// HTTP 状态码只表达「哪一类失败」，真正的原因藏在正文的业务码里：
//
//	Trae    HTTP 200 + event:error {"code":4026}   → 上下文超限
//	Trae    HTTP 200 + event:error {"code":4008}   → 配额用尽
//	豆包    HTTP 200 + {"code":710022004}          → 人机验证风控
//	iFlow   HTTP 200 + {"status":"434"}            → apiKey 无效
//	OpenAI  HTTP 400 + {"error":{"code":"context_length_exceeded"}}
//
// 此前这些码只被 response_state.go 拿去给**日志**分类，客户端拿到的永远是
// 一个 HTTP 整数。于是「上游说上下文超限」在用户侧表现为
// 「502 服务暂时不可用，请稍后重试」——指错方向，用户只会一直重试。
//
// ## 两个层次分开表达
//
//	UpstreamCodeOf        —— 上游原样报的码（日志要原值，便于对照上游文档）
//	NormalizeUpstreamCode —— 归一成稳定对外码（客户端要能按它分支，
//	                         不能因为上游改了措辞就漂移）
//
// 关联：internal/httpsrv/errcodes.go（对外错误信封）、
//      internal/app/response_state.go（日志分类，用的是同一批业务码）。
package app

import (
	"encoding/json"
	"regexp"
	"strings"
)

// 对外稳定错误码（客户端可据此分支；不随上游措辞变化而漂移）
const (
	CodeUpstreamGeneric   = "upstream_error"
	CodeUpstreamContext   = "context_length_exceeded"
	CodeUpstreamQuota     = "upstream_quota_exhausted"
	CodeUpstreamRateLimit = "rate_limit_exceeded"
	CodeUpstreamAuth      = "upstream_auth_failed"
	CodeUpstreamModel     = "model_not_found"
	// CodeUpstreamParam 上游不接受本次请求的参数
	//
	// 刻意**不复用** invalid_request_error：那个 type 在本站表示
	// 「请求体连 JSON 都不合法 / messages 为空」这类本地校验失败，
	// 而这里表示「请求合法、但上游不认这个字段」——用户的处理动作
	// 完全不同（前者改请求结构，后者改字段写法或让管理员开字段兼容）。
	// 同一个 type 表达两件事，客户端就无法区分该找谁。
	CodeUpstreamParam = "upstream_invalid_request"
	CodeUpstreamTimeout   = "upstream_timeout"
	CodeUpstreamVerifying = "upstream_verification_required"
	// CodeUpstreamQueue 上游排队中（Qoder 10605 / RESOURCE_LIMIT）
	//
	// 语义是「请求没被执行，等 N 秒再来」，既不是凭据失效也不是额度耗尽：
	// 冷却按上游给的秒数，对外 429 + Retry-After，客户端据此退避。
	CodeUpstreamQueue = "upstream_queued"
)

// upstreamCodeFields 业务码可能出现的字段名（顺序即优先级）
var upstreamCodeFields = []string{"code", "status", "status_code", "error_code", "errno"}

// UpstreamCodeOf 从上游错误体里提取业务码（**上游原样值，不翻译**）
//
// 形状覆盖（全部来自线上实测）：
//
//	{"error":{"code":"context_length_exceeded"}}   OpenAI 系
//	{"error":{"code":4008,"message":"..."}}        Trae / 部分中转（数字）
//	{"code":4026,"message":"..."}                  顶层
//	{"status":"434","msg":"Invalid apiKey"}        iFlow（用 status 表达）
//	{"error":{"type":"insufficient_quota"}}        只给 type 不给 code
//
// 返回空串表示认不出——调用方据此回落到 HTTP 状态码，不要瞎猜。
func UpstreamCodeOf(body []byte) string {
	if len(body) == 0 {
		return ""
	}
	// 逐层还原被转义成字符串的 JSON：Qoder 这类上游把真实业务码
	// 套在 2~3 层字符串信封里，不还原只能看到外层的 403。
	text := unescapeJSONText(string(body))
	var doc map[string]any
	if json.Unmarshal(body, &doc) == nil {
		if c := codeInObject(doc, 0); c != "" {
			// 外层给的是 HTTP 状态码（403/429/5xx）→ 往里找真正的业务码。
			// 只看外层会把「排队 10605」记成「403 凭据失效」。
			if !isGatewayStatusCode(c) {
				return c
			}
			if inner := upstreamCodeFromText(text); inner != "" && !isGatewayStatusCode(inner) {
				return inner
			}
			return c
		}
	}
	// 非 JSON（纯文本错误体）：按文本里的 code 字样兜底
	return upstreamCodeFromText(text)
}

// gatewayStatusCodes 这些码是 HTTP 层的状态回显，不是上游业务码
//
// 出现在 {"code":"403"} 这种位置时只说明「网关拒绝了」，真正原因在更里层。
var gatewayStatusCodes = map[string]bool{
	"400": true, "401": true, "402": true, "403": true, "404": true,
	"405": true, "408": true, "409": true, "413": true, "415": true,
	"422": true, "429": true, "500": true, "501": true, "502": true,
	"503": true, "504": true,
}

// isGatewayStatusCode 该码是否是 HTTP 状态回显
func isGatewayStatusCode(code string) bool {
	return gatewayStatusCodes[strings.TrimSpace(code)]
}

// codeInObject 递归找业务码（最多下探 3 层，防御异常深嵌）
//
// 顺序有讲究：**error 子对象优先**。OpenAI 系把业务码放在 error 里，
// 而顶层也可能有 status（如 HTTP 层的 {"status":200}），先查顶层会误判。
func codeInObject(m map[string]any, depth int) string {
	if m == nil || depth > 3 {
		return ""
	}
	if e, ok := m["error"]; ok && e != nil {
		if sub, ok := e.(map[string]any); ok {
			if c := codeInObject(sub, depth+1); c != "" {
				return c
			}
		}
	}
	// error 子对象没给出码时，退一步看它的 type 字段（部分上游只报 type）
	if e, ok := m["error"].(map[string]any); ok && e != nil {
		if s := codeScalar(e["type"]); s != "" {
			return s
		}
	}
	for _, k := range upstreamCodeFields {
		if c := codeScalar(m[k]); c != "" {
			return c
		}
	}
	return ""
}

// upstreamCodeTextRes 纯文本错误体里的业务码（顺序即优先级）
var upstreamCodeTextRes = []*regexp.Regexp{
	regexp.MustCompile(`"code"\s*:\s*"([A-Za-z0-9_.\-]{2,64})"`),
	regexp.MustCompile(`"code"\s*:\s*([0-9]{2,12})`),
	regexp.MustCompile(`(?i)\b(?:error_)?code[\s:=]+([A-Za-z0-9_.\-]{2,64})`),
}

// upstreamCodeFromText 从纯文本错误体里抓业务码
func upstreamCodeFromText(text string) string {
	if strings.TrimSpace(text) == "" {
		return ""
	}
	// 先找非网关状态码的业务码（10605 / 4026 …），全都只是状态回显时
	// 才退回第一个匹配——否则 "Qoder 上游 403：{...10605...}" 永远取到 403。
	fallback := ""
	for _, re := range upstreamCodeTextRes {
		for _, m := range re.FindAllStringSubmatch(text, 8) {
			if len(m) != 2 {
				continue
			}
			c := codeScalar(m[1])
			if c == "" {
				continue
			}
			if !isGatewayStatusCode(c) {
				return c
			}
			if fallback == "" {
				fallback = c
			}
		}
	}
	return fallback
}

// codeScalar 把「码字段」的值转成字符串，并过滤掉表示成功的值
//
// 必须过滤成功值：错误路径上也可能出现 {"status":200} 这种 HTTP 层回显，
// 把它当业务码返回给客户端会让「上下文超限」变成「200 成功」。
func codeScalar(v any) string {
	var s string
	switch t := v.(type) {
	case string:
		s = strings.TrimSpace(t)
	case float64:
		s = trimNumStr(t)
	case int:
		s = Itoa(t)
	case int64:
		s = Itoa64(t)
	case bool:
		return ""
	}
	if s == "" {
		return ""
	}
	switch strings.ToLower(s) {
	case "0", "200", "ok", "success", "successful", "none", "null", "true":
		return ""
	}
	return s
}

// 业务码的归一（原值 → 稳定对外码）见 upstream_code_norm.go。
