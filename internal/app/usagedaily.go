// 日用量汇总：把每次请求的用量先累加到 Redis 的「分钟桶」，再由调度器
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"log"
	"strconv"
	"strings"
)

// usageMinPrefix Redis 分钟桶键前缀（服务端键另加配置前缀，Scan/DoPrefixed 已透明处理）
const usageMinPrefix = "usage:min:"

// usageMinTTL 分钟桶的兜底过期时间（秒）
//
// 正常流程下桶刷完即删，这个 TTL 只兜「进程崩溃 / 刷库持续失败」的残留：
// 过期即丢弃，不会让 Redis 无限膨胀。取 24 小时，给足人工排查与补刷的时间。
const usageMinTTL = 24 * 3600

// usageBucketField 分钟桶里的字段解析结果
// 详细决策记录已移入知识库与提交说明。
const (
	metricOK    = "ok"
	metricFail  = "fail"
	metricPT    = "pt"
	metricCT    = "ct"
	metricCache = "cache"
	metricMS    = "ms"
	metricMSN   = "msn"
	modelPrefix = "m:"
)

// UsageDailyAdd 累加一次请求的用量到当前分钟桶
// 详细决策记录已移入知识库与提交说明。
func (a *App) UsageDailyAdd(p LogParams) {
	if a.Redis == nil {
		return
	}
	now := a.Now()
	day := now.Format("2006-01-02")
	uid := BillingUserID(p.Client)
	srcID := 0
	if p.Source != nil {
		srcID = intOf(p.Source, "id")
	}

	// 桶键 = 该分钟起点的 Unix 秒（用秒而不是格式化字符串，刷桶时可直接反解）
	minute := now.Unix() - now.Unix()%60
	key := usageMinPrefix + Itoa64(minute)

	base := day + "|" + Itoa(uid) + "|" + Itoa(srcID) + "|"

	// 各指标独立自增：即使中间某条失败，其余仍然记账（不做事务）。
	// 统计允许极小概率偏差，但要保证「不会因为一条失败就整体丢失」。
	incr := func(field string, delta float64) {
		if delta == 0 {
			return
		}
		_ = a.Redis.HIncrByFloat(key, field, delta)
	}

	if p.Success {
		incr(base+metricOK, 1)
		// token 只统计成功请求（与明细表既有口径一致：失败请求 token 恒为 0，
		// 但显式按 Success 判断更不容易出错）
		incr(base+metricPT, float64(p.Tokens.Prompt))
		incr(base+metricCT, float64(p.Tokens.Completion))
		incr(base+metricCache, float64(p.Tokens.Cached))
		// 耗时平均只计入 response_ms>0 的成功请求（与旧 SQL 的 AVG 口径一致）
		if p.MS > 0 {
			incr(base+metricMS, float64(p.MS))
			incr(base+metricMSN, 1)
		}
		// 模型维度：用独立字段名承载，刷库时写入另一张表。
// 详细决策记录已移入知识库与提交说明。
		if m := truncateUTF8(p.Model, 100); m != "" {
			incr(base+modelPrefix+m, 1)
			incr(base+modelPrefix+m+":pt", float64(p.Tokens.Prompt))
			incr(base+modelPrefix+m+":ct", float64(p.Tokens.Completion))
			incr(base+modelPrefix+m+":cache", float64(p.Tokens.Cached))
		}
	} else {
		incr(base+metricFail, 1)
	}

	// 兜底 TTL：桶正常刷完会被删，这里只防残留
	_, _ = a.Redis.Expire(key, usageMinTTL)
}

// UsageDailyFlush 把已完成的分钟桶刷入汇总表
// 详细决策记录已移入知识库与提交说明。
func (a *App) UsageDailyFlush() (buckets, rows int) {
	if a.Redis == nil {
		return 0, 0
	}
	// 当前分钟起点：桶时间戳小于它的才是「已完成」
	nowSec := a.Now().Unix()
	curMinute := nowSec - nowSec%60

	keys, err := a.Redis.ScanAll(usageMinPrefix + "*")
	if err != nil || len(keys) == 0 {
		return 0, 0
	}
	for _, k := range keys {
		// Scan 已剥离配置前缀，这里拿到的是 "usage:min:<秒>"
		tsStr := strings.TrimPrefix(k, usageMinPrefix)
		if tsStr == k {
			continue // 防御性跳过：不是本前缀的键
		}
		ts, e := strconv.ParseInt(tsStr, 10, 64)
		if e != nil {
			a.Redis.Del(k) // 键名不是预期格式，删掉避免每轮重复扫到
			continue
		}
		if ts >= curMinute {
			continue // 当前分钟还没走完，留到下一轮
		}

		fields, err := a.Redis.HGetAll(k)
		if err != nil || len(fields) == 0 {
			a.Redis.Del(k)
			continue
		}
		n := a.flushUsageBucket(fields)
		if n < 0 {
			// 部分 UPSERT 失败：保留桶让下一轮重试。
			// 重试会重复累加已成功的行，所以实现上用「先删桶、失败再放回」
			// 并不成立；这里选择保留并记录——统计偏差优于静默丢数据。
			log.Printf("[usage] 分钟桶 %s 刷库部分失败，保留待下一轮重试", tsStr)
			continue
		}
		a.Redis.Del(k)
		buckets++
		rows += n
	}
	return buckets, rows
}

// usageSrcKey 源维度的聚合键（day × uid × src）
type usageSrcKey struct {
	day string
	uid int
	src int
}

// usageSrcAgg 源维度的累加值
type usageSrcAgg struct {
	ok, fail, pt, ct, cache, msSum, msN int64
}

// ---- 合并自 usagedaily_part2.go ----

// 本文件由 usagedaily.go 按职责拆分而来（原文件超 200 行硬上限）。

// usageModelAgg 模型维度的累加值
//
// 除次数外还带 token 三路（2026-11-24）：管理端趋势图悬停要展示
// 「某用户某模型产生了多少 token」，只有次数无法回答这个问题。
// 口径与 usage_daily 一致：仅成功请求；cached 是 prompt 的子集。
type usageModelAgg struct {
	n, pt, ct, cache int64
}

// parseUsageBucket 把桶的字段集合解析成两个维度的聚合
//
// 纯函数（不碰 Redis/DB），便于单独验证字段解析规则。
// 返回：源维度聚合、模型维度聚合（"day|uid|model" → 次数与 token）。
func parseUsageBucket(fields map[string]string) (map[usageSrcKey]*usageSrcAgg, map[string]*usageModelAgg) {
	srcMap := map[usageSrcKey]*usageSrcAgg{}
	modelMap := map[string]*usageModelAgg{}

	for field, valStr := range fields {
		// 字段名固定四段：day|uid|src|metric
		parts := strings.SplitN(field, "|", 4)
		if len(parts) != 4 {
			continue
		}
		uid, e1 := strconv.Atoi(parts[1])
		src, e2 := strconv.Atoi(parts[2])
		if e1 != nil || e2 != nil {
			continue
		}
		day, metric := parts[0], parts[3]

		// 模型维度：第四段是 m:<模型名>[:pt|:ct|:cache]。SplitN 限 4 段，
		// 因此模型名里即使含 '|' 也会完整保留在 metric 内。
		if strings.HasPrefix(metric, modelPrefix) {
			rest := strings.TrimPrefix(metric, modelPrefix)
			if rest == "" {
				continue
			}
			// 按后缀切出指标类型；模型名本身可能含冒号（如 ollama 的
			// "llama3:8b"），所以只认结尾这三个精确后缀，其余整串当模型名。
			kind, model := "", rest
			for _, suf := range []string{":cache", ":pt", ":ct"} {
				if strings.HasSuffix(rest, suf) {
					kind, model = strings.TrimPrefix(suf, ":"), strings.TrimSuffix(rest, suf)
					break
				}
			}
			if model == "" {
				continue
			}
			v, _ := strconv.ParseFloat(valStr, 64)
			k := day + "|" + Itoa(uid) + "|" + model
			agg := modelMap[k]
			if agg == nil {
				agg = &usageModelAgg{}
				modelMap[k] = agg
			}
			switch kind {
			case "":
				agg.n += int64(v)
			case "pt":
				agg.pt += int64(v)
			case "ct":
				agg.ct += int64(v)
			case "cache":
				agg.cache += int64(v)
			}
			continue
		}

		v, _ := strconv.ParseFloat(valStr, 64)
		k := usageSrcKey{day: day, uid: uid, src: src}
		agg := srcMap[k]
		if agg == nil {
			agg = &usageSrcAgg{}
			srcMap[k] = agg
		}
		switch metric {
		case metricOK:
			agg.ok += int64(v)
		case metricFail:
			agg.fail += int64(v)
		case metricPT:
			agg.pt += int64(v)
		case metricCT:
			agg.ct += int64(v)
		case metricCache:
			agg.cache += int64(v)
		case metricMS:
			agg.msSum += int64(v)
		case metricMSN:
			agg.msN += int64(v)
		}
	}
	return srcMap, modelMap
}

// flushUsageBucket 把单个桶的字段集合 UPSERT 进汇总表
//
// 返回写入的行数；返回 -1 表示存在失败（调用方据此保留桶重试）。
func (a *App) flushUsageBucket(fields map[string]string) int {
	srcMap, modelMap := parseUsageBucket(fields)
	n, failed := a.writeUsageSrcRows(srcMap)
	if m, f := a.writeUsageModelRows(modelMap); f {
		failed = true
	} else {
		n += m
	}
	if failed {
		return -1
	}
	return n
}

// writeUsageSrcRows 写源维度汇总行，返回（写入行数, 是否有失败）
func (a *App) writeUsageSrcRows(srcMap map[usageSrcKey]*usageSrcAgg) (int, bool) {
	n := 0
	failed := false
	for k, agg := range srcMap {
		// 全零行不写：省掉无意义的空行
		if agg.ok == 0 && agg.fail == 0 && agg.pt == 0 && agg.ct == 0 &&
			agg.cache == 0 && agg.msSum == 0 && agg.msN == 0 {
			continue
		}
		// 参数全部绑定，无字符串拼接
		_, _, err := a.DB.Exec(
			`INSERT INTO usage_daily
				(day, user_id, source_id, ok_n, fail_n, prompt_tokens, completion_tokens,
				 cached_tokens, ms_sum, ms_n)
			 VALUES (?,?,?,?,?,?,?,?,?,?)
			 ON DUPLICATE KEY UPDATE
				ok_n = ok_n + VALUES(ok_n),
				fail_n = fail_n + VALUES(fail_n),
				prompt_tokens = prompt_tokens + VALUES(prompt_tokens),
				completion_tokens = completion_tokens + VALUES(completion_tokens),
				cached_tokens = cached_tokens + VALUES(cached_tokens),
				ms_sum = ms_sum + VALUES(ms_sum),
				ms_n = ms_n + VALUES(ms_n)`,
			k.day, k.uid, k.src, agg.ok, agg.fail, agg.pt, agg.ct,
			agg.cache, agg.msSum, agg.msN)
		if err != nil {
			log.Printf("[usage] 写 usage_daily 失败（%s/%d/%d）：%v", k.day, k.uid, k.src, err)
			failed = true
			continue
		}
		n++
	}
	return n, failed
}

// ---- 合并自 usagedaily_part3.go ----

// 本文件由 usagedaily.go 按职责拆分而来（原文件超 200 行硬上限）。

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
// 详细决策记录已移入知识库与提交说明。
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
		 WHERE r.created_at >= ? AND r.status <> 2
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
