// 本文件由 logging.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"log"
)

// LogRequest 写请求日志并更新各类计数
//
// 返回新插入的 request_logs.id（0 = 写入失败）。
//
// **为什么必须返回 id**（2026-12-05）：cost 列原先没有任何写入点——
// 扣费发生在 LogRequest 之后（需要 request_log_id 关联余额流水），
// 而 BillingCharge 拿到的是调用方传进去的 0，于是 request_logs.cost
// 永远是默认值 0.000000。实测生产库 3541 条日志 SUM(cost)=0，
// 而 balance_logs 有 22442 笔、合计 -327 元，两者完全对不上：
// 钱包「消费去向」按档位拆分、按模型算成本全部归零，
// 定价决策没有任何数据支撑。
//
// 所以由本函数把 id 交回去，BillingCharge 再用它回写 cost。
// 调用方必须在**同一个 goroutine 内**先 LogRequest 再 BillingCharge，
// 否则 UPDATE 会跑在 INSERT 之前（行还不存在，影响 0 行，静默丢失）。
func (a *App) LogRequest(p LogParams) int64 {
	// 载荷落盘/降级决策见 logging_payload.go 的 resolvePayload
	dbBody, dbErrBody, payloadPath, parts := a.resolvePayload(p)

	var clientID, sourceID, sourceKeyID any
	var keyNote string
	if p.Client != nil {
		clientID = p.Client.KeyID
	}
	if p.Source != nil {
		sourceID = intOf(p.Source, "id")
	}
	if p.SourceKey != nil {
		sourceKeyID = intOf(p.SourceKey, "id")
		keyNote = truncateUTF8(strOf(p.SourceKey, "note"), 100)
	}

	ttft := p.TTFTMs
	if !p.Stream {
		ttft = -1
	}

	reqAt := p.RequestedAt
	if reqAt.IsZero() {
		reqAt = a.Now()
	}

	// 诊断列取值（ql / qlInt）与列顺序统一在 logging_rowvals.go：
	// 那里按 NOT NULL 与否分开取，缺值的诊断计数写 0 而不是 NULL——
	// 早期写 NULL 会让整条 INSERT 报 1048 并被静默吞掉，
	// 表现为「请求全成功、日志全没有」。

	// 写库：有占位行就 UPDATE 补齐，没有则照旧 INSERT（见 logging_pending.go）。
	//
	// 两条路径共用 logging_rowvals.go 的列清单与 logging_rowwrite.go 的 SQL 生成，
	// 列顺序只有一处定义，不会出现「INSERT 有这列、UPDATE 漏了这列」。
	//
	// mydb.Pool.Exec 的返回顺序是 (affected, lastInsertID, err)。
	// **2026-12-06 修**：这里原写作 `insertID, _, err :=`，于是 insertID 拿到的
	// 是「影响行数」——INSERT 恒为 1。后果是连锁的：
	//   request_logs.cost 回写永远 UPDATE id=1（行不存在）→ 全库 cost=0；
	//   balance_logs.request_log_id 全为 1 → 流水与日志彻底对不上。
	vals := logRowVals(p, reqAt, ttft, a.locOrUTC(), clientID, sourceID, sourceKeyID, keyNote,
		dbBody, dbErrBody, payloadPath)
	insertID := p.PendingID
	var err error
	if insertID > 0 {
		insertID, err = a.updateLogRow(insertID, vals)
	} else {
		insertID, err = a.insertLogRow(vals)
	}
	if err != nil {
		// 日志失败不能影响响应，但绝不能静默：这条曾被吞掉，导致
		// 「请求全成功、日志全没有」，排查时完全看不出原因。
		log.Printf("[log] 请求日志写入失败（不影响本次响应）：%v", err)
		return 0
	}

	// 分段正文（落盘降级且单段超限时）：日志行插入后写，需要 log_id 关联
	if len(parts) > 0 {
		a.PayloadPartsWrite(insertID, parts)
	}

	// 全站累计 token（独立表，BIGINT 无上限）
	if p.Success {
		// 2026-12-11 修正重复计缓存。
		//
		// 旧公式 prompt + completion + cached 把缓存加了两遍：OpenAI/DeepSeek
		// 形状的上游，prompt_tokens **已经包含** cached_tokens。实测全库
		// cached > prompt 的行是 0，说明本站所有源都属于这一形状，
		// 正确总量应为 prompt + completion。
		//
		// 但不能简单写成 prompt + completion：Anthropic 形状的上游把
		// cache_read_input_tokens 单列、input_tokens 不含它（见
		// SplitUsage 的同类说明）。SplitUsage 的三项之和恰好是
		// max(prompt, cached) + completion：两种形状都不重复、也不少计，
		// 且负值钳制与扣费路径共用同一份实现。
		parts := SplitUsage(p.Tokens)
		sum := int(parts.Hit + parts.Miss + parts.Out)
		if sum > 0 {
			a.DB.Exec(
				`INSERT INTO usage_totals (id, total_tokens) VALUES (1, ?)
				 ON DUPLICATE KEY UPDATE total_tokens = total_tokens + ?`, sum, sum)
		}
	}

	// 日用量汇总（见 usagedaily.go）：只写 Redis 分钟桶，不直接写库。
	//
	// 必须放在「日志已成功写库」之后：统计与明细同源，日志没落库就不该计入，
	// 否则会出现「图表有数、日志查不到」的对不上账。
	a.UsageDailyAdd(p)

	// 客户端密钥请求数
	if p.Client != nil {
		a.DB.Exec("UPDATE client_keys SET request_count = request_count + 1 WHERE id = ?", p.Client.KeyID)
	}

	// 源累计
	if p.Source != nil {
		col := "fail_count"
		if p.Success {
			col = "success_count"
		}
		a.DB.Exec("UPDATE api_sources SET request_count = request_count + 1, "+col+" = "+col+" + 1 WHERE id = ?",
			intOf(p.Source, "id"))
	}

	// 上游密钥计数
	if p.SourceKey != nil {
		a.sourceKeyCount(intOf(p.SourceKey, "id"), p.Success, p.HTTP)
	}
	return insertID
}
