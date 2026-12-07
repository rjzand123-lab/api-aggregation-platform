// 源级自定义请求头（api_sources.extra_headers）的键名黑名单与保存期校验。
//
// ## 修的是什么（审查 06 🟡6）
//
// 改造前 mergeExtraHeaders（upstream_part2.go）只过滤 CR/LF，**不筛键名**，
// 而调用顺序是「身份头先、extra 后」，ForwardOnceCtx 又用 req.Header.Set
// 逐个写 —— 后到的覆盖先到的。于是管理员在源配置里填一条
// {"Authorization": "Bearer <别人的 key>"} 就能：
//   - 让本源的请求带着被覆盖的身份发给上游（真实 key 不生效、调用记在别人账号上）；
//   - 或把本站 key 送给第三方 URL 的控制者（配合 SSRF 白名单通过的公网地址）。
//
// Go 的 Request.write 会自行排除 Host/Content-Length/Transfer-Encoding/Trailer，
// 所以走私面是干净的；缺的正是 Authorization / Cookie / X-Api-Key 这一层。
//
// ## 两层防线
//
//   - 保存时就报错（normalizeSaveSource → ValidateExtraHeaders）：管理员立刻
//     知道这条配置非法，而不是运行期被静默跳过；
//   - 运行期再兜一次（mergeExtraHeaders）：历史上已经存进库的脏配置不会因为
//     这一版没改数据就漏过去。跳过的是那一条头，而不是整个源的配置。
package app

import (
	"log"
	"strings"
	"sync"
)

// forbiddenExtraHeaders 禁止由源自定义头覆盖的键名（小写）。
//
// 只收「身份 / 连接语义」这两类：它们是网关自己说了算的，
// 允许覆盖等于把鉴权与报文边界交给源配置。
// 自定义业务头（如 X-Request-Id、anthropic-beta）不在此列，仍可自由添加。
var forbiddenExtraHeaders = map[string]bool{
	"authorization":       true,
	"proxy-authorization": true,
	"cookie":              true,
	"set-cookie":          true,
	"x-api-key":           true,
	"api-key":             true,
	"host":                true,
	"content-length":      true,
	"transfer-encoding":   true,
	"connection":          true,
	"keep-alive":          true,
	"upgrade":             true,
	"te":                  true,
	"trailer":             true,
}

// extraHeaderRejectReason 该键名/键值被拒的原因（空串 = 允许）
func extraHeaderRejectReason(name, value string) string {
	n := strings.ToLower(strings.TrimSpace(name))
	if n == "" {
		return "附加请求头里有空键名"
	}
	if forbiddenExtraHeaders[n] || strings.HasPrefix(n, "proxy-") {
		return "附加请求头不能设置「" + name + "」：该头由网关按渠道凭据生成，" +
			"允许覆盖会让请求带着别人的身份发出（请改用密钥/凭据字段）"
	}
	if strings.ContainsAny(name, "\r\n") || strings.ContainsAny(value, "\r\n") {
		return "附加请求头「" + name + "」含换行符：会造成请求头注入，已拒绝"
	}
	return ""
}

// ValidateExtraHeaders 保存源时校验自定义请求头（返回可读错误，空串 = 通过）
//
// 键名按大小写不敏感比对：Header.Set 本身也是大小写不敏感的，
// 只挡小写等于没挡。
func ValidateExtraHeaders(headers map[string]string) string {
	for k, v := range headers {
		if msg := extraHeaderRejectReason(k, v); msg != "" {
			return msg
		}
	}
	return ""
}

// mergeExtraHeadersWarned 已告警过的键名（运行期只告警一次，避免每请求刷屏）
var mergeExtraHeadersWarned sync.Map

// warnForbiddenExtraHeader 运行期跳过非法头时留一条可排查的日志（每个键名一次）
func warnForbiddenExtraHeader(name, why string) {
	if _, loaded := mergeExtraHeadersWarned.LoadOrStore(strings.ToLower(name), true); loaded {
		return
	}
	log.Printf("源配置 extra_headers 的「%s」已被忽略：%s", name, why)
}
