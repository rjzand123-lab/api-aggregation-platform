// 用户端日志的行渲染（与 userlogs.go 的查询分离）。
//
// 为什么要单独渲染：管理端 logRowsToMaps 输出的字段面是给管理员看的
// （含 payload_path、error_source、protocol_findings 等内部诊断信息），
// 直接复用会把内部细节暴露给用户。这里只挑用户自查真正需要的字段，
// 并**脱敏错误文案**（不带上游源真名、密钥备注等内部标识）。
//
// 列口径（2026-11-28 按需求对齐管理端）：
//
//	接收时间 / 返回时间 / 客户端（密钥备注名）/ 模型 / 流 / 状态 / 码 /
//	耗时 / 输入-输出-缓存 / 错误 / 操作
//
// 「实际走的源」一列已按要求去掉（排查源粘性时改看详情），因此 source_name
// 不再下发——不下发比前端拿到却不显示更安全，少一个泄露面。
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
			// 错误文案脱敏：管理端的 error_message 可能含源名/密钥备注
			"error": userLogSafeError(strOf(r, "error_message")),
			// 请求来源 IP（2026-12-11）：用户自查「我的密钥是从哪儿被用的」。
			//
			// 这是盗号/密钥泄露的第一手证据：如果他本人在家调 API，日志里
			// 却出现别的城市的 IP，那几笔消耗就不是他花的。
			// 只下发最终认定 IP 与直连地址；代理头原文对普通用户没有意义，
			// 反而会把「他可能用了 VPN」这种判断成本推给用户。
			"client_ip":        strOf(r, "client_ip"),
			"client_ip_direct": strOf(r, "client_ip_direct"),
		})
	}
	return out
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

// userLogErrorInternalMarkers 内部标识的两条固定写法
//
// 这两个模式来自写入端的**确定格式**（不是猜词）：
//
//	internal/app/failover_round_part2.go  "源「"+name+"」#"+id
//	internal/app/failover_keyskip.go      "key id="+id+"（"+note+"）"
//
// 为什么要脱敏：日志页按需求已去掉「实际走的源」一列，若错误文案里还写着
// 源名与源 id，等于从侧门把刚隐藏的信息漏回去；密钥备注虽属用户自己的，
// 但夹在「key id=5（备注）」这种内部句式里对用户没有价值，只会增加误读。
var userLogErrorInternalMarkers = regexp.MustCompile(
	`源「[^」]*」#\d+|key id=\d+（[^）]*）`)

// userLogURLLike 匹配错误文案里形如 URL 的片段（http/https）。
//
// 纵深防御：上游凭据可能被拼进请求 URL 的 query（如豆包 msToken），而
// *url.Error 的文本会带上完整 URL。产生处已在 app.redactURLError 脱敏，
// 但历史数据、其它错误来源仍可能把带 query 的 URL 带进来；用户端展示前
// 再兜一次，抹掉 query/fragment，只留 scheme+host+path。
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

// userLogSafeError 错误文案脱敏
//
// 四件事：截断（避免超长堆栈撑爆页面）+ 替换内部标识（源名/源 id/内部
// 密钥句式）+ 抹掉 URL query 中的凭据 + 保持空串语义。
//
// 边界：只替换上面两条**有确定格式**的内部标记，不做「看到像名词就删」
// 的模糊清洗——那会误伤正常的错误描述，让用户看不懂失败原因。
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
