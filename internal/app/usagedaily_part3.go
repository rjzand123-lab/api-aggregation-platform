// 本文件由 usagedaily.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"log"
	"strconv"
	"strings"
	"time"
)

// writeUsageModelRows 写模型维度汇总行，返回（写入行数, 是否有失败）
func (a *App) writeUsageModelRows(modelMap map[string]*usageModelAgg) (int, bool) {
	n := 0
	failed := false
	for key, agg := range modelMap {
		parts := strings.SplitN(key, "|", 3)
		if len(parts) != 3 || agg == nil {
			continue
		}
		// 全零行不写：省掉无意义的空行（次数与 token 都为 0）
		if agg.n == 0 && agg.pt == 0 && agg.ct == 0 && agg.cache == 0 {
			continue
		}
		uid, err := strconv.Atoi(parts[1])
		if err != nil {
			continue
		}
		_, _, err = a.DB.Exec(
			`INSERT INTO usage_daily_model
				(day, user_id, model, n, prompt_tokens, completion_tokens, cached_tokens)
			 VALUES (?,?,?,?,?,?,?)
			 ON DUPLICATE KEY UPDATE
				n = n + VALUES(n),
				prompt_tokens = prompt_tokens + VALUES(prompt_tokens),
				completion_tokens = completion_tokens + VALUES(completion_tokens),
				cached_tokens = cached_tokens + VALUES(cached_tokens)`,
			parts[0], uid, parts[2], agg.n, agg.pt, agg.ct, agg.cache)
		if err != nil {
			log.Printf("[usage] 写 usage_daily_model 失败（%s/%d/%s）：%v", parts[0], uid, parts[2], err)
			failed = true
			continue
		}
		n++
	}
	return n, failed
}

// UsageDailyBackfill 用现有 request_logs 回填汇总表
//
// 用途：功能上线时把历史明细一次性折算成汇总，让图表立刻有历史曲线，
// 而不是等新数据慢慢积累。
//
// 幂等：采用「覆盖式」UPSERT（+= 改为 =），同一天重复回填结果一致，
// 不会把数字翻倍——这一点很关键，因为上线后管理员可能手工再跑一次。
// 覆盖的代价：若某天既有回填又有分钟桶实时累计写入了部分行，会被回填值覆盖。
// 因此本函数只应在「补历史」场景使用（实时写入早于可回填范围时无影响）。
func (a *App) UsageDailyBackfill(days int) (int, error) {
	if days <= 0 {
		days = 90
	}
	cutoff := a.Now().AddDate(0, 0, -days).Format("2006-01-02")

	// 源维度回填（LEFT JOIN 兼容未绑定用户的超级密钥与已删密钥的日志）
	_, _, err := a.DB.Exec(
		`INSERT INTO usage_daily
			(day, user_id, source_id, ok_n, fail_n, prompt_tokens, completion_tokens,
			 cached_tokens, ms_sum, ms_n)
		 SELECT DATE(r.created_at) d,
		        COALESCE(k.user_id, 0) uid,
		        COALESCE(r.source_id, 0) sid,
		        SUM(r.status = 1) ok_n,
		        SUM(r.status = 0) fail_n,
		        COALESCE(SUM(CASE WHEN r.status = 1 THEN r.prompt_tokens ELSE 0 END),0) pt,
		        COALESCE(SUM(CASE WHEN r.status = 1 THEN r.completion_tokens ELSE 0 END),0) ct,
		        COALESCE(SUM(CASE WHEN r.status = 1 THEN r.cached_tokens ELSE 0 END),0) cache,
		        COALESCE(SUM(CASE WHEN r.status = 1 AND r.response_ms > 0 THEN r.response_ms ELSE 0 END),0) ms_sum,
		        SUM(CASE WHEN r.status = 1 AND r.response_ms > 0 THEN 1 ELSE 0 END) ms_n
		 FROM request_logs r LEFT JOIN client_keys k ON k.id = r.client_key_id
		 WHERE r.created_at >= ?
		 GROUP BY d, uid, sid
		 ON DUPLICATE KEY UPDATE
			ok_n = VALUES(ok_n), fail_n = VALUES(fail_n),
			prompt_tokens = VALUES(prompt_tokens), completion_tokens = VALUES(completion_tokens),
			cached_tokens = VALUES(cached_tokens),
			ms_sum = VALUES(ms_sum), ms_n = VALUES(ms_n)`,
		cutoff)
	if err != nil {
		return 0, err
	}

	// 模型维度回填（含 token 三列，2026-11-24 追加）
	//
	// 覆盖式 UPSERT（= 而不是 +=）：回填是「重建某段历史」，重复执行结果一致。
	// token 口径与 usage_daily 相同：仅 status=1 的成功请求计入。
	_, _, err = a.DB.Exec(
		`INSERT INTO usage_daily_model
			(day, user_id, model, n, prompt_tokens, completion_tokens, cached_tokens)
		 SELECT DATE(r.created_at) d, COALESCE(k.user_id, 0) uid, r.model, COUNT(*),
		        COALESCE(SUM(r.prompt_tokens),0) pt,
		        COALESCE(SUM(r.completion_tokens),0) ct,
		        COALESCE(SUM(r.cached_tokens),0) cache
		 FROM request_logs r LEFT JOIN client_keys k ON k.id = r.client_key_id
		 WHERE r.created_at >= ? AND r.status = 1 AND r.model <> ''
		 GROUP BY d, uid, r.model
		 ON DUPLICATE KEY UPDATE
			n = VALUES(n),
			prompt_tokens = VALUES(prompt_tokens),
			completion_tokens = VALUES(completion_tokens),
			cached_tokens = VALUES(cached_tokens)`,
		cutoff)
	if err != nil {
		return 0, err
	}

	rows, _ := a.DB.Query("SELECT COUNT(*) c FROM usage_daily")
	if len(rows) > 0 {
		return intOf(rows[0], "c"), nil
	}
	return 0, nil
}

// itoa64 int64 转字符串
func itoa64(v int64) string { return strconv.FormatInt(v, 10) }

// usageRecentDays 生成「含今天往前 n 天」的日期列表（升序，用于图表补齐空白天）
func usageRecentDays(now time.Time, n int) []string {
	out := make([]string, 0, n)
	for i := n - 1; i >= 0; i-- {
		out = append(out, now.AddDate(0, 0, -i).Format("2006-01-02"))
	}
	return out
}
