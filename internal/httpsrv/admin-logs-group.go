// 管理端请求日志分组：按「日期 + 时间窗口」把明细聚合成 groups。
//
// 从 adminlogs.go 拆出（原文件超 200 行硬上限）。
package httpsrv

import (
	"aiapigo/internal/app"
	"time"
)

// logGroupBySession 按会话指纹聚合（空指纹归到同一个「无会话ID」组）。
//
// 空指纹组的明细条数已由 SQL 侧封顶（logSessionEmptyCap），这里只负责归组，
// 组上的 capped 标记让前端说明「只显示了最近 N 条」。
func logGroupBySession(list []map[string]any) []map[string]any {
	groups := []map[string]any{}
	byKey := map[string]map[string]any{}
	for _, it := range list {
		fp := strOf(it, "session_fp")
		if g, ok := byKey[fp]; ok {
			g["items"] = append(g["items"].([]map[string]any), it)
			continue
		}
		g := map[string]any{
			"session_fp": fp,
			"items":      []map[string]any{it},
		}
		if fp == "" {
			g["capped"] = logSessionEmptyCap
		}
		byKey[fp] = g
		groups = append(groups, g)
	}
	return groups
}

// logGroupByWindow 按「日期 + 窗口序号」把明细聚合成 groups
//
// winSize 为 0 时每行单独一组（group=none）。
func logGroupByWindow(list []map[string]any, winSize int64) []map[string]any {
	// 组装 groups：前端 admin-logs.js 读 d.groups（每组含 items）
	groups := []map[string]any{}
	if winSize > 0 && len(list) > 0 {
		// 按「日期 + 窗口序号」聚合
		order := []string{}
		byKey := map[string]*map[string]any{}
		for _, it := range list {
			ts := parseLogTime(strOf(it, "created_at"))
			day := time.Unix(ts, 0).Format("2006-01-02")
			dayStart := parseLogTime(day + " 00:00:00")
			win := (ts - dayStart) / winSize
			// 合并键必须与 SQL 侧（admin-logs-groupsql.go 的 logWindowCols）逐字一致：
			// 日期 + 窗口序号 + 客户端 + 模型。旧实现只按「日期 + 窗口」合并，
			// 与页面文案「同客户端 + 同模型 + 同一窗口归为一行」不符——两个客户端的
			// 请求会被合成一组，明细弹窗标题只显示第一个客户端的名字。
			key := day + "|" + app.Itoa(int(win)) + "|" +
				app.Itoa(intOfAny(it, "client_key_id")) + "|" + strOf(it, "model")
			if g, ok := byKey[key]; ok {
				items := (*g)["items"].([]map[string]any)
				(*g)["items"] = append(items, it)
			} else {
				startSec := dayStart + win*winSize
				endSec := dayStart + (win+1)*winSize - 1
				if endSec > dayStart+86400-1 {
					endSec = dayStart + 86400 - 1
				}
				g := map[string]any{
					"window": ts,
					"start":  time.Unix(startSec, 0).Format("2006-01-02 15:04"),
					"end":    time.Unix(endSec, 0).Format("2006-01-02 15:04"),
					"items":  []map[string]any{it},
				}
				byKey[key] = &g
				order = append(order, key)
			}
		}
		for _, k := range order {
			groups = append(groups, *byKey[k])
		}
	} else {
		for _, it := range list {
			groups = append(groups, map[string]any{
				"client_key_id": it["client_key_id"],
				"model":         it["model"],
				"window":        0,
				"start":         it["created_at"],
				"end":           it["created_at"],
				"items":         []map[string]any{it},
			})
		}
	}
	return groups
}
