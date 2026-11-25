// 本文件由 adminusers.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

// countByUser 按 user_id 聚合计数（用户列表一次查完，避免 N+1）
//
// table 只接受代码内常量（调用方写死 client_keys / api_sources），
// 不来自用户输入，因此拼进 SQL 没有注入面。
func (s *Server) countByUser(table string) map[int]int {
	out := map[int]int{}
	if table != "client_keys" && table != "api_sources" {
		return out
	}
	rows, err := s.App.DB.Query(
		"SELECT user_id, COUNT(*) c FROM " + table +
			" WHERE user_id IS NOT NULL GROUP BY user_id")
	if err != nil {
		return out
	}
	for _, r := range rows {
		out[intOfAny(r, "user_id")] = intOfAny(r, "c")
	}
	return out
}

// ---------------------------------------------------------------- 用户管理
