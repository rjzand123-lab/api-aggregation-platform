// 请求日志的载荷落盘/降级决策（从 logging_part2.go 拆出）。
// 取舍直接决定 request_logs 体积：历史上 4xx 大字段曾堆出 1.22GB 空洞。
// 关联：payload.go / payload_part3.go（落盘与降级实现）。
package app

// body4xxFallbackBytes 4xx 请求体落盘失败时的入库上限（4KB）。
// 降级只发生在磁盘故障期，应尽量少写库；4KB 足以看清请求结构与报错参数。
const body4xxFallbackBytes = 4096

// errorBodyFallbackBytes 载荷记录关闭时上游错误体的入库上限（64KB）。
// 上游错误体通常只有几百字节到几 KB，64KB 足以覆盖完整原文，
// 同时避免上游返回异常大页面时把 request_logs 撑大。
const errorBodyFallbackBytes = 65536

// resolvePayload 决定本次日志载荷怎么存（落盘/降级入库/不入库）。
// 返回：入库请求体、入库错误体、落盘相对路径、降级分段正文。
// 开关开：正文与错误体完整落盘，失败降级写库（2MB 分段）。
// 开关关：错误体最多留 errorBodyFallbackBytes；4xx 请求体优先落盘，
//         失败才降级入库（body4xxFallbackBytes）。
func (a *App) resolvePayload(p LogParams) (dbBody, dbErrBody any, payloadPath any, parts []PayloadPart) {
	// 载荷记录：开关打开时正文压缩落盘（不截断），库里只留相对路径；
	// 落盘失败自动降级写库（超 2MB 分段），全链路绝不截断。
	// 开关关闭时：上游错误体留一小段入库（429/400 排查用），
	// 4xx 请求体优先落盘、失败降级入库（见下方 else 分支的说明）。

	if a.PayloadLogEnabled() {
		var bodyPtr, errPtr *string
		if len(p.Body) > 0 {
			s := string(p.Body)
			bodyPtr = &s
		}
		if len(p.ErrorBody) > 0 {
			s := string(p.ErrorBody)
			errPtr = &s
		}
		relPath, inlineBody, inlineErr, seg := a.PayloadStore(bodyPtr, errPtr)
		if relPath != "" {
			payloadPath = relPath
		}
		if inlineBody != nil {
			dbBody = *inlineBody
		}
		if inlineErr != nil {
			dbErrBody = *inlineErr
		}
		parts = seg
	} else {
		if len(p.ErrorBody) > 0 {
			// 上游原文是平台管理员排查的主要依据：载荷记录关闭时也要留完整
			// 错误体（mediumtext 可容纳），只设 64KB 上限防异常大响应撑表。
			dbErrBody = truncateUTF8(string(p.ErrorBody), errorBodyFallbackBytes)
		}
// 4xx 请求体：优先落盘，落盘失败才降级入库（2026-11-26 修）。
// 原先直接写 64KB 进 request_body，反复增删把表堆出 1.22GB 空洞，
// ALTER 超时；现改为落盘优先、失败降级 4KB。降级上限必须远小于
// 64KB：磁盘故障期不能重新灌出大字段；4KB 足够看清请求结构与报错参数。
		if len(p.Body) > 0 && p.HTTP >= 400 && p.HTTP < 500 {
			bodyStr := string(p.Body)
			res := a.PayloadWrite(&bodyStr, nil)
			if res.Error == "" && res.Path != "" {
				payloadPath = res.Path
				a.PayloadAlertClear()
			} else {
				// 落盘失败：与开关打开时同口径，标记降级告警让管理员可见
				if res.Error != "" {
					a.PayloadAlertMark(res.Error)
				}
				dbBody = truncateUTF8(bodyStr, body4xxFallbackBytes)
			}
		}
	}

	return
}
