// 用户概览的缓存覆盖率说明：只列协议层确定不解析缓存的源，
// 其余源当天 cached=0 可能是真没命中，不能标成不上报替用户抹掉分母。
// Trae agent-v3 的 token_usage 已解析 cached_tokens 并写入 usage_daily，不在列表内。
// 返回的输入/命中量只用于展示拆分，不参与扣费。
package httpsrv

// cacheUnreportedProtocols 确定不提供缓存明细的接入协议。
//
// Trae agent-v3 的 token_usage 已上报缓存命中字段（2026-12-25 核实），
// 清空列表后 trae 按正常 reported 口径计入覆盖率。
var cacheUnreportedProtocols = []string{}

// cacheCoverage 不上报缓存渠道的今日输入与其中已记录的命中量。
type cacheCoverage struct {
	prompt int
	cached int
}

// cacheStateOf 后台源列表用的缓存可用状态：
//
//	reported   协议会解析缓存（当天为 0 可能只是真没命中）
//	unreported 协议确定不提供缓存明细（显示「未提供」而非 0%）
//	unknown    源已删除或协议缺失，无法判断
func cacheStateOf(protocol string) string {
	if protocol == "" {
		return "unknown"
	}
	for _, p := range cacheUnreportedProtocols {
		if p == protocol {
			return "unreported"
		}
	}
	return "reported"
}

// userCacheCoverage 某用户今日来自「不上报缓存」协议的输入与命中量。
//
// 读日汇总表而非明细：与概览其余数字同源，清空请求日志后仍然可见。
// 查询失败按 0 处理——这只是解释性信息，不能让整个 /me 接口失败。
func (s *Server) userCacheCoverage(uid int) cacheCoverage {
	var out cacheCoverage
	if len(cacheUnreportedProtocols) == 0 {
		return out
	}
	// 占位符由固定的协议列表生成，不含任何外部输入，不存在 SQL 拼接注入面。
	marks := ""
	args := make([]any, 0, len(cacheUnreportedProtocols)+1)
	args = append(args, uid)
	for i, p := range cacheUnreportedProtocols {
		if i > 0 {
			marks += ","
		}
		marks += "?"
		args = append(args, p)
	}
	row, err := s.App.DB.QueryRow(
		`SELECT COALESCE(SUM(u.prompt_tokens),0) p,
		        COALESCE(SUM(u.cached_tokens),0) c
		 FROM usage_daily u JOIN api_sources s ON s.id = u.source_id
		 WHERE u.user_id = ? AND u.day = CURDATE()
		   AND s.protocol IN (`+marks+`)`, args...)
	if err != nil {
		return out
	}
	out.prompt = intOfAny(row, "p")
	out.cached = intOfAny(row, "c")
	return out
}
