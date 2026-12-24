// 用户端日志的行渲染（与查询分离）。
// 管理端 logRowsToMaps 字段面含内部诊断，不能复用；这里只挑用户需要的字段。
// 错误详情与请求载荷只给管理员看：用户端不下发 error 文本、不下发 has_payload。
package httpsrv

// userLogRows 把查询结果转成用户端契约字段
func userLogRows(rows []map[string]any) []map[string]any {
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		out = append(out, map[string]any{
			"id":          intOfAny(r, "id"),
			"key_name":    strOf(r, "client_name"),
			"model":       strOf(r, "model"),
			"stream":      intOfAny(r, "stream") == 1,
			"ok":          intOfAny(r, "status") == 1,
			"status_code": intOfAny(r, "status_code"),
			// 接收时间：优先 recv_at（站点收到请求的毫秒级时刻），
			// 老数据没有该列时回落 requested_at，再回落 created_at。
			//
			// 为什么要分「接收」与「返回」两列：只给一个时间点时，用户无法
			// 判断慢在哪一段——是排队等上游，还是上游本身慢。
			"recv_at":           userLogFirstTime(r, "recv_at", "requested_at", "created_at"),
			"resp_at":           userLogFirstTime(r, "created_at"),
			"response_ms":       intOfAny(r, "response_ms"),
			"ttft_ms":           intOfAny(r, "ttft_ms"),
			"prompt_tokens":     intOfAny(r, "prompt_tokens"),
			"completion_tokens": intOfAny(r, "completion_tokens"),
			"cached_tokens":     intOfAny(r, "cached_tokens"),
			"cost":              floatOfAny(r["cost"]),
			"finish_reason":     strOf(r, "finish_reason"),
			"messages_count":    intOfAny(r, "messages_count"),
			"created_at":        strOf(r, "created_at"),
			// 请求来源 IP（用户自查密钥是否被盗用）：只下发最终认定 IP 与直连地址，
			// 代理头原文对普通用户无意义。
			"client_ip":        strOf(r, "client_ip"),
			"client_ip_direct": strOf(r, "client_ip_direct"),
		})
	}
	return out
}

// userLogFirstTime 按顺序取第一个非空时间字段
//
// 单独抽出来是因为「接收时间」有三个候选来源，写成三层嵌套三元会很难读；
// 而且这种回落链在别处还会出现（老数据的列缺失是常态）。
func userLogFirstTime(r map[string]any, keys ...string) string {
	for _, k := range keys {
		if v := strOf(r, k); v != "" {
			return v
		}
	}
	return ""
}
