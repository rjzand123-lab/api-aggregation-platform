// 用户概览的缓存覆盖率说明（2026-12-11）。
//
// ## 为什么需要它
//
// Trae 协议的用量事件只有 prompt/completion/total 三个数，解析器拿不到
// 缓存命中量，因此这类源的 cached_tokens 恒为 0。若把它直接算作「未命中」，
// 用户看到的命中率会被严重拉低——实测同一天 WB 98.3%、Trae 0%，
// 合并后只有约 50%，用户会以为额度包或统计出了问题。
//
// ## 判定边界
//
// 只列 **协议层确定不解析缓存** 的源。其它源即使当天 cached=0，也可能是
// 真的一次没命中，不能标成「不上报」，否则等于替用户把未命中从分母里抹掉。
//
// 返回的两个值都是今日汇总的子集，只用于展示拆分，**不参与任何扣费**。
package httpsrv

// cacheUnreportedProtocols 确定不提供缓存明细的接入协议。
//
// trae：token_usage 事件无缓存字段（缓存数需另调商业用量接口，尚未接入）。
// qoder：用量直接透传上游 chunk，是否含缓存取决于上游；历史上一直为 0，
// 但没有证据证明它一定不报，故暂不列入，避免把真实未命中误标成缺失。
var cacheUnreportedProtocols = []string{"trae"}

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
