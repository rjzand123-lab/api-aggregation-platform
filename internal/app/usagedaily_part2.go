// 本文件由 usagedaily.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"log"
	"strconv"
	"strings"
)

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
			k := day + "|" + itoa(uid) + "|" + model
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
