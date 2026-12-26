// 用户额外额度的「消耗明细」查询（独立成文件：查流水，与额度本身的增删改数据源不同）。
package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
)

// absOf 取绝对值（消费流水存负数，展示用正数）
func absOf(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

// grantUsage 额度消耗明细：回答「哪把密钥在花这份额度」。
// 数据来源是流水里 client_key_id 非空的 consume 行；只取该用户名下密钥、且只统计
// 「额外额度生效期间」的时段（否则会把免费档历史消费算进来）。
func (s *Server) grantUsage(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	uid := appInt(body, "id")
	if uid <= 0 {
		apiErr(w, "参数错误", 400)
		return
	}
	// 阶段 6：流水读来源切到 balance_logs_v2（存在且启用时）——旧表 15 天
	// 清理后「近 30 天用量」会缺前 15 天，v2 才能覆盖整个窗口（金额 µ 元 → 元）。
	table := s.balanceLogsTable()
	costCol, costFmt := "SUM(l.amount) AS cost", floatOfAny
	if table == "balance_logs_v2" {
		costCol = "SUM(l.amount_u) AS cost_u"
		costFmt = func(v any) float64 { return app.MicroYuanFloat(int64OfAny(map[string]any{"v": v}, "v")) }
	}
	rows, err := s.App.DB.Query(
		`SELECT k.id AS key_id, k.name AS key_name,
		        COUNT(*) AS req_n,
		        SUM(l.prompt_tokens + l.completion_tokens + l.cached_tokens) AS tokens,
		        `+costCol+`
		 FROM `+table+` l
		 JOIN client_keys k ON k.id = l.client_key_id
		 WHERE l.user_id = ? AND l.type = 'consume'
		   AND l.client_key_id IS NOT NULL
		   AND l.created_at >= NOW() - INTERVAL 30 DAY
		 GROUP BY k.id, k.name
		 ORDER BY tokens DESC
		 LIMIT 50`, uid)
	if err != nil {
		apiErr(w, "查询失败", 500)
		return
	}
	list := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		list = append(list, map[string]any{
			"key_id":   intOfAny(row, "key_id"),
			"key_name": strOf(row, "key_name"),
			"req_n":    intOfAny(row, "req_n"),
			"tokens":   intOfAny(row, "tokens"),
			// 消费流水金额为负（扣减），展示时取绝对值便于阅读
			"cost": absOf(costFmt(row["cost"])),
		})
	}
	apiOK(w, map[string]any{"usage": list})
}
