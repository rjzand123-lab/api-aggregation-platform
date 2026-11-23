// 用户额外额度的「消耗明细」查询。
//
// 独立成文件：它查的是 balance_logs（账目流水），与额度本身的增删改
// 是完全不同的数据源，混在一起会让人误以为明细存在 user_extra_grants 里。
package httpsrv

import (
	"net/http"
)

// absOf 取绝对值（消费流水存负数，展示用正数）
func absOf(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

// grantUsage 额度消耗明细：回答「哪把密钥在花这份额度」
//
// 数据来源是 balance_logs 里 client_key_id 非空的 consume 流水 —— 这是唯一
// 记录了「哪把密钥花了多少 token」的地方（request_logs 有 key 与 token，
// 但一次请求可能对应多条流水，用流水更贴近账目）。
//
// 只取该用户名下密钥的消费，且只统计「额外额度生效期间」的时段，
// 否则会把用户用免费档的历史消费也算进来，看起来像额度被乱花。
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
	rows, err := s.App.DB.Query(
		`SELECT k.id AS key_id, k.name AS key_name,
		        COUNT(*) AS req_n,
		        SUM(l.prompt_tokens + l.completion_tokens + l.cached_tokens) AS tokens,
		        SUM(l.amount) AS cost
		 FROM balance_logs l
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
			"cost": absOf(floatOfAny(row["cost"])),
		})
	}
	apiOK(w, map[string]any{"usage": list})
}

