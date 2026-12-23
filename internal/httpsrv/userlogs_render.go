// 用户端日志的行渲染（与查询分离）。
// 管理端 logRowsToMaps 字段面含内部诊断，不能复用；这里只挑用户需要的字段。
// 错误文案按状态码生成固定脱敏说明，不下发上游原文/源名/密钥备注等内部标识。
// 不下发 source_name 等内部字段。
package httpsrv

import (
	"net/url"
	"regexp"
	"strings"
)

// userLogRows 把查询结果转成用户端契约字段
func userLogRows(rows []map[string]any) []map[string]any {
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		out = append(out, map[string]any{
			"id":          intOfAny(r, "id"),
			"key_name":    strOf(r, "client_name"),
			"model":       strOf(r, "model"),
			"stream":      intOfAny(r, "stream") == 1,
			"ok":          intOfAny(r, "status") == 1,
			"status_code": intOfAny(r, "status_code"),
			// 接收时间：优先 recv_at（站点收到请求的毫秒级时刻），
			// 老数据没有该列时回落 requested_at，再回落 created_at。
			//
			// 为什么要分「接收」与「返回」两列：只给一个时间点时，用户无法
			// 判断慢在哪一段——是排队等上游，还是上游本身慢。
			"recv_at":           userLogFirstTime(r, "recv_at", "requested_at", "created_at"),
			"resp_at":           userLogFirstTime(r, "created_at"),
			"response_ms":       intOfAny(r, "response_ms"),
			"ttft_ms":           intOfAny(r, "ttft_ms"),
			"prompt_tokens":     intOfAny(r, "prompt_tokens"),
			"completion_tokens": intOfAny(r, "completion_tokens"),
			"cached_tokens":     intOfAny(r, "cached_tokens"),
			"cost":              floatOfAny(r["cost"]),
			"finish_reason":     strOf(r, "finish_reason"),
			"messages_count":    intOfAny(r, "messages_count"),
			"created_at":        strOf(r, "created_at"),
			// 有载荷才给「查看请求」按钮（与 userlogpayload.go 的归属校验配套：
			// 按钮只是入口，真正的越权防线在后端）
			"has_payload": intOfAny(r, "has_payload") == 1,
			// 用户端只给按状态码生成的脱敏说明，不下发上游原文/内部诊断
			"error": userLogFriendlyError(intOfAny(r, "status_code"), strOf(r, "error_message")),
			// 请求来源 IP（用户自查密钥是否被盗用）：只下发最终认定 IP 与直连地址，
			// 代理头原文对普通用户无意义。
			"client_ip":        strOf(r, "client_ip"),
			"client_ip_direct": strOf(r, "client_ip_direct"),
		})
	}
	return out
}

// userLogFriendlyError 用户端错误列：按状态码给固定可操作说明。
//
// 上游原文可能含源名、账号、套餐、密钥等内部信息，只留管理端日志；
// 用户只需要知道「下一步该做什么」。无状态码但有错误时也回固定文案。
func userLogFriendlyError(status int, raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	switch {
	case status == 400 || status == 413 || status == 422:
		return "请求参数不合法或上下文超限，请调整请求后重试"
	case status == 401:
		return "API 密钥无效或已失效"
	case status == 402:
		return "账户余额不足，请充值后重试"
	case status == 403:
		return "无权调用或上游要求验证，请联系管理员"
	case status == 404:
		return "模型或接口不存在"
	case status == 429:
		return "请求过于频繁或额度受限，请稍后重试"
	case status >= 500:
		return "上游服务异常，请稍后重试"
	}
	return "请求失败，请稍后重试"
}

// userLogFirstTime 按顺序取第一个非空时间字段
//
// 单独抽出来是因为「接收时间」有三个候选来源，写成三层嵌套三元会很难读；
// 而且这种回落链在别处还会出现（老数据的列缺失是常态）。
func userLogFirstTime(r map[string]any, keys ...string) string {
	for _, k := range keys {
		if v := strOf(r, k); v != "" {
			return v
		}
	}
	return ""
}

// userLogErrorInternalMarkers 内部标识的两条固定写法（来自写入端确定格式，
// 例如 "源「"+name+"」#"+id / "key id="+id+"（"+note+"）"）。
// 日志页已去掉「实际走的源」列，错误文案里不能从侧门漏回去；
// 密钥备注夹在内部句式里对用户无价值。
var userLogErrorInternalMarkers = regexp.MustCompile(
	`源「[^」]*」#\d+|key id=\d+（[^）]*）`)

// userLogURLLike 匹配错误文案里的 http(s) URL 片段。
// 纵深防御：上游凭据可能拼在 URL query 中；用户端展示前抹掉 query/fragment，
// 只留 scheme+host+path（产生处已在 app.redactURLError 脱敏）。
var userLogURLLike = regexp.MustCompile(`https?://[^\s"'<>]+`)

// userLogRedactURLs 把文本里每个 URL 的 query/fragment 抹成 ***。
func userLogRedactURLs(s string) string {
	return userLogURLLike.ReplaceAllStringFunc(s, func(raw string) string {
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" {
			return raw
		}
		var b strings.Builder
		b.WriteString(u.Scheme)
		b.WriteString("://")
		b.WriteString(u.Host)
		b.WriteString(u.EscapedPath())
		if u.RawQuery != "" || u.ForceQuery {
			b.WriteString("?***")
		}
		if u.Fragment != "" {
			b.WriteString("#***")
		}
		return b.String()
	})
}

// userLogSafeError 错误文案脱敏（截断 + 替换内部标识 + 抹 URL query + 保持空串）。
// 只替换有确定格式的内部标记，不做模糊清洗，避免误伤正常错误描述。
func userLogSafeError(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	s = userLogErrorInternalMarkers.ReplaceAllString(s, "上游渠道")
	// 第二层兜底：抹掉 URL query（上游凭据常在 query 里，见 userLogURLLike）
	s = userLogRedactURLs(s)
	const max = 200
	if len([]rune(s)) > max {
		return string([]rune(s)[:max]) + "…"
	}
	return s
}
