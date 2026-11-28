// 输入预算的**历史反推**：从 request_logs 推断每个模型实际能吃多少。
//
// 从 inputbudget.go 拆出（原文件超 200 行硬上限）。
//
// 这是最可靠的数据来源：它基于**已发生的事实**（这个请求确实成功了、
// 上游确实报了这么多 token），比任何主动探测都可信，且零成本零风险。
package app

import (
	"log"
	"math"
)

// QueryInputBudgetSamples 从 request_logs 反推各模型的输入规模样本
//
// 为什么用 prompt_tokens 而不是 prompt_chars_sent：
// prompt_tokens 是**上游实际回报**的 token 数，直接可比窗口；
// 字符数要经过估算器换算，而估算器本身就有误差（见 contextbudget.go）。
// 有上游回报值就绝不用估算值。
//
// 只统计有 token 回报的请求：prompt_tokens=0 的行要么是零用量失败，
// 要么是老数据没采到，都不能用于推断容量。
func (a *App) QueryInputBudgetSamples(sinceDays int) ([]inputBudgetSample, error) {
	if a.DB == nil {
		return nil, nil
	}
	if sinceDays <= 0 {
		sinceDays = 30
	}
	rows, err := a.DB.Query(
		`SELECT source_id, model,
		        SUM(CASE WHEN response_state = 'ok' AND prompt_tokens > 0 THEN 1 ELSE 0 END) AS ok_n,
		        COALESCE(MAX(CASE WHEN response_state = 'ok' THEN prompt_tokens ELSE 0 END), 0) AS max_ok_tok,
		        SUM(CASE WHEN response_state = 'zero_usage' THEN 1 ELSE 0 END) AS zero_n,
		        COALESCE(MIN(CASE WHEN response_state = 'zero_usage' AND prompt_tokens > 0
		                          THEN prompt_tokens END), 0) AS min_zero_tok
		   FROM request_logs
		  WHERE created_at >= NOW() - INTERVAL ? DAY
		    AND source_id IS NOT NULL
		    AND model <> ''
		  GROUP BY source_id, model`,
		sinceDays)
	if err != nil {
		return nil, err
	}
	out := make([]inputBudgetSample, 0, len(rows))
	for _, r := range rows {
		s := inputBudgetSample{
			SourceID:      intOf(r, "source_id"),
			Model:         strOf(r, "model"),
			OkCount:       intOf(r, "ok_n"),
			MaxOkTokens:   intOf(r, "max_ok_tok"),
			ZeroCount:     intOf(r, "zero_n"),
			MinZeroTokens: intOf(r, "min_zero_tok"),
		}
		if s.SourceID <= 0 || s.Model == "" {
			continue
		}
		out = append(out, s)
	}
	return out, nil
}

// DeriveInputBudget 从样本推算输入预算（纯函数，便于单测）
//
// **返回值语义**：它就是 CtxBudget.Tokens，即「messages 部分能占多少 token」，
// 直接与估算的输入 token 比较（见 contexttrim.go 的 msgBudget）。
//
// 注意这与「标称窗口」不是同一层：标称窗口要先扣输出预留与安全边际
// 才得到 input_budget（见 contextbudget_part2.go）。而这里的推算值来自
// 「历史上真实成功过的 prompt_tokens」——那个数字**本来就是实际输入量**，
// 上游已经按它扣过输出空间了，所以不需要再扣一遍输出预留。
//
// 返回 0 表示「数据不足，不敢断言」，调用方应保持 NULL 并考虑主动探测。
//
// 推算逻辑（三步，保守优先）：
//
//	① 成功样本太少 → 0（不猜）
//	② 基准 = 历史最大成功 token × 安全系数
//	③ 若存在零用量样本，上限再压到 min(基准, 最小零用量 token)
//	   因为「在 X 规模已经失败」比「在 Y 规模成功过」更能界定上限
//
// 为什么 ③ 要取最小零用量而不是最大：一个模型可能在 30 万、40 万、50 万
// 都失败过，真实上限一定在 30 万以下——取最大值会把上限抬到 50 万，
// 等于放过了一批必然失败的请求。
func DeriveInputBudget(s inputBudgetSample) int {
	if s.OkCount < inputBudgetMinSamples {
		return 0
	}
	if s.MaxOkTokens <= 0 {
		return 0
	}
	base := int(math.Floor(float64(s.MaxOkTokens) * inputBudgetSafetyRatio))
	// 零用量样本界定了「已知会失败的规模」，上限必须低于它
	if s.ZeroCount > 0 && s.MinZeroTokens > 0 && s.MinZeroTokens < base {
		base = s.MinZeroTokens
	}
	if base < inputBudgetMinTokens {
		return 0
	}
	return base
}

// DeriveInputBudgetFor 导出给 HTTP 层的包装（供后台 dry-run 预览）
//
// 只做一次纯函数调用，不落库——dry_run 的意义就是「先看结论再决定」。
func (a *App) DeriveInputBudgetFor(s inputBudgetSample) int {
	return DeriveInputBudget(s)
}

// BackfillInputBudgets 用历史日志回填 model_meta.input_budget_tokens
//
// 返回实际写入的条数。只写**比现有值更小**的预算：
//
//	input_budget_tokens 的语义是「本次请求最多能发这么多输入」，
//	填大了会让本该被拦的请求发出去（正是要修的问题）；
//	填小了只会多拦一点（保守方向，可接受）。
//
// 因此现有值更小时保留现有值——它可能是更严格的人工实测结论。
func (a *App) BackfillInputBudgets(sinceDays int) int {
	samples, err := a.QueryInputBudgetSamples(sinceDays)
	if err != nil {
		log.Printf("输入预算回填: 查询历史样本失败: %v", err)
		return 0
	}
	written := 0
	for _, s := range samples {
		budget := DeriveInputBudget(s)
		if budget <= 0 {
			continue
		}
		if a.writeInputBudgetIfTighter(s.SourceID, s.Model, budget) {
			written++
		}
	}
	if written > 0 {
		a.l1.del("model_meta_all")
		log.Printf("输入预算回填: 写入 %d 个模型（扫描 %d 个）", written, len(samples))
	}
	return written
}

// writeInputBudgetIfTighter 只在「新值更小或原值为 NULL」时写入
func (a *App) writeInputBudgetIfTighter(sourceID int, model string, budget int) bool {
	if sourceID <= 0 || model == "" || budget <= 0 {
		return false
	}
	if _, _, err := a.DB.Exec(
		`INSERT INTO model_meta (source_id, model_id) VALUES (?, ?)
		 ON DUPLICATE KEY UPDATE model_id = model_id`, sourceID, model); err != nil {
		return false
	}
	// 单条 SQL 完成「更小才更新」的判定，避免「先读后写」的竞态
	affected, _, err := a.DB.Exec(
		`UPDATE model_meta SET input_budget_tokens = ?
		  WHERE source_id = ? AND model_id = ?
		    AND (input_budget_tokens IS NULL OR input_budget_tokens > ?)`,
		budget, sourceID, model, budget)
	if err != nil {
		return false
	}
	return affected > 0
}
