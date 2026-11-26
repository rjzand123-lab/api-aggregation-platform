// 请求日志的载荷落盘/降级决策。
//
// 从 logging_part2.go 拆出（原文件超 200 行硬上限）。
//
// 这一段的取舍直接决定 request_logs 的体积，改动前务必读完注释：
// 历史上「4xx 请求体直接写 mediumtext」曾把线上表堆出 1.22GB 空洞
// （实际数据仅 37MB），导致加一列的 ALTER TABLE 要几十秒、超过连接读超时。
//
// 关联：logging_part2.go（调用方 LogRequest）、payload.go / payload_part3.go（落盘与降级实现）。
package app

// body4xxFallbackBytes 4xx 请求体「落盘失败时」的入库上限（4KB）
//
// 为什么单独定义而不是复用 PayloadDBChunkBytes（2MB）：后者的语义是
// 「开关打开、落盘失败时的分段降级上限」，那是**完整的正文兜底**，
// 允许 2MB。而本条路径的降级只发生在磁盘故障期，此时应当尽量少写库
// （正是大字段反复增删把表堆出 1.2GB 空洞）。4KB 足以看清 4xx 的
// 请求结构与报错参数，把异常期的库体积增长压到可忽略。
const body4xxFallbackBytes = 4096

// resolvePayload 决定本次日志的载荷怎么存：落盘 / 降级入库 / 不入库
//
// 返回：入库的请求体、入库的错误体、落盘相对路径、降级分段正文
//
// 两条路径（开关开 / 开关关）的**降级保护都保留**——功能不能因为
// 存储策略调整而丢失，任何情况下排查都要能看到原始请求：
//
//	开关打开：正文与错误体都完整落盘；落盘失败降级写库（2MB 分段）
//	开关关闭：错误体留 1000 字符入库；4xx 请求体**优先落盘**，
//	         落盘失败才降级入库（上限 4KB）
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
			dbErrBody = truncateUTF8(string(p.ErrorBody), 1000)
		}
		// 4xx 请求体：优先落盘，落盘失败才降级入库（2026-11-26 修）
		//
		// 原来这里写的是 truncateUTF8(body, 65536) 直接进 request_body
		// （mediumtext，单条上限 16MB），**完全不尝试落盘**。实测后果：
		//   · 线上表 request_logs 实际数据只有 37MB，
		//     但 Data_free（删除后的空洞）高达 1.22GB
		//   · InnoDB 删除只标记不归还空间，每条 64KB 的大字段反复增删，
		//     空洞越积越大；加一列 ALTER 要遍历这 1.2GB 重建整表，
		//     实测跑了几十秒，超过连接读超时 → 迁移看起来「失败」但列其实加上了
		//
		// 现在的策略与开关打开时**保持一致**（落盘优先、失败降级，功能不丢）：
		//   ① 落盘成功 → 库里只留 payload_path，排查时看文件（不截断，比原 64KB 更完整）
		//   ② 落盘失败 → 降级写入库，上限 4KB（body4xxFallbackBytes）
		//
		// 为什么降级上限必须远小于原来的 64KB：降级是「磁盘故障」时的兜底，
		// 属异常状态而非日常路径。若仍按 64KB 写，一次磁盘故障期就会重新
		// 灌出大量大字段、把刚回收的空洞又堆起来——那正是本次要根治的问题。
		// 4KB 足以看清 4xx 的请求结构与报错参数，又不至于撑大表。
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
