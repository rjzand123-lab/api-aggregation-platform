// 异常交叉分析 · 三条线索的查询实现（2026-12-11）。
//
// 从 admincross.go 拆出（原文件 296 行，超 240 死线）。拆分依据是职责：
// admincross.go 管「路由 + 阈值常量 + 总览组装」，本文件只回答
// 「哪条 SQL 能找出这类行为」。
//
// 三条线索共用同一个网段归并表达式（crossSegExpr），因为「算不算同一段」
// 只应该有一处定义——分开写两份的话，改段长时必然漏一处，表现为
// 「登录 IP 按 /24 判断、交叉分析按 /16 统计」这种自相矛盾。
package httpsrv

import (
	"aiapigo/internal/app"
)

// crossKeySegments 线索①：同一密钥在窗口内从多个不同网段调用
//
// SQL 分两步（子查询 → 归并）而不是一条带 HAVING 的聚合，因为
// 「网段」不是库里的一列：它是 client_ip 的函数，得先算出来才能数。
// 先按 (密钥, 网段) 去重，再按密钥数网段个数——避免「同一网段调用
// 一万次」被算成一万个网段。
func (s *Server) crossKeySegments(hours int) []map[string]any {
	rows, err := s.App.DB.Query(
		`SELECT ck.id AS key_id, ck.name AS key_name, u.id AS user_id, u.username,
		        COUNT(*) AS seg_n, SUM(g.n) AS call_n, MAX(g.last_at) AS last_at
		   FROM (
		         SELECT client_key_id, `+crossSegExpr("client_ip")+` AS seg, COUNT(*) AS n, MAX(created_at) AS last_at
		           FROM request_logs
		          WHERE created_at >= DATE_SUB(NOW(), INTERVAL ? HOUR)
		            AND client_key_id IS NOT NULL AND client_ip <> ''
		          GROUP BY client_key_id, seg
		        ) g
		   JOIN client_keys ck ON ck.id = g.client_key_id
		   LEFT JOIN users u ON u.id = ck.user_id
		  GROUP BY ck.id, ck.name, u.id, u.username
		 HAVING seg_n >= ?
		  ORDER BY seg_n DESC, call_n DESC
		  LIMIT 100`, hours, crossMinSegments)
	if err != nil {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, map[string]any{
			"key_id":    intOfAny(row, "key_id"),
			"key_name":  strOf(row, "key_name"),
			"user_id":   intOfAny(row, "user_id"),
			"username":  strOf(row, "username"),
			"segments":  intOfAny(row, "seg_n"),
			"calls":     intOfAny(row, "call_n"),
			"last_at":   strOf(row, "last_at"),
			// 判断依据必须一起下发：管理员看到「5 个网段」才知道为什么上榜，
			// 否则只是一个没有解释的数字，无法据此判断要不要处理。
			"reason": "同一密钥在窗口内从 " + app.Itoa(intOfAny(row, "seg_n")) + " 个不同网段调用",
		})
	}
	return out
}

// crossAccountKeys 线索②：同一账号的多个密钥同时在不同网段活跃
//
// 与线索①的区别：①是「一个密钥被多人用」，②是「一个账号开了多个密钥
// 各自在不同地方用」。前者是转卖，后者是账号共享——处理方式不同
// （转卖该封密钥，共享该跟用户谈），所以必须分开列。
func (s *Server) crossAccountKeys(hours int) []map[string]any {
	rows, err := s.App.DB.Query(
		`SELECT u.id AS user_id, u.username,
		        COUNT(DISTINCT g.key_id) AS key_n,
		        COUNT(*) AS seg_n, SUM(g.n) AS call_n
		   FROM (
		         SELECT client_key_id AS key_id, `+crossSegExpr("client_ip")+` AS seg, COUNT(*) AS n
		           FROM request_logs
		          WHERE created_at >= DATE_SUB(NOW(), INTERVAL ? HOUR)
		            AND client_key_id IS NOT NULL AND client_ip <> ''
		          GROUP BY client_key_id, seg
		        ) g
		   JOIN client_keys ck ON ck.id = g.key_id
		   JOIN users u ON u.id = ck.user_id
		  GROUP BY u.id, u.username
		 HAVING seg_n >= ? AND key_n >= 2
		  ORDER BY seg_n DESC, key_n DESC
		  LIMIT 100`, hours, crossMinSegments)
	if err != nil {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, map[string]any{
			"user_id":  intOfAny(row, "user_id"),
			"username": strOf(row, "username"),
			"keys":     intOfAny(row, "key_n"),
			"segments": intOfAny(row, "seg_n"),
			"calls":    intOfAny(row, "call_n"),
			"reason": "同一账号的 " + app.Itoa(intOfAny(row, "key_n")) + " 个密钥分布在 " +
				app.Itoa(intOfAny(row, "seg_n")) + " 个网段",
		})
	}
	return out
}

// crossRegisterBursts 线索③：同一网段短时间注册大量账号
//
// 数据源是 users.created_at（注册时刻）与 users.last_login_ip。
//
// 为什么用 last_login_ip 而不是「注册时的 IP」：库里没有存注册 IP，
// 而新注册的账号往往立刻登录一次，last_login_ip 就等价于注册来源。
// 这条口径的局限必须说清楚——注册后没登录过的账号不进统计（它的
// last_login_ip 还是空串），所以这份名单是「下限」不是「全量」。
func (s *Server) crossRegisterBursts() []map[string]any {
	rows, err := s.App.DB.Query(
		`SELECT `+crossSegExpr("last_login_ip")+` AS seg, COUNT(*) AS user_n,
		        GROUP_CONCAT(username ORDER BY id SEPARATOR ', ') AS names,
		        MAX(created_at) AS last_at
		   FROM users
		  WHERE created_at >= DATE_SUB(NOW(), INTERVAL ? HOUR)
		    AND last_login_ip <> ''
		  GROUP BY seg
		 HAVING user_n >= ?
		  ORDER BY user_n DESC
		  LIMIT 100`, crossRegisterHours, crossMinAccounts)
	if err != nil {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, map[string]any{
			"segment": strOf(row, "seg"),
			"users":   intOfAny(row, "user_n"),
			// 用户名截断到 500 字符：前端展示空间有限，完整名单可以
			// 点进用户列表按注册时间筛。
			//
			// 已知局限：MySQL 的 group_concat_max_len 默认 1024 **字节**，
			// 账号数很多时 GROUP_CONCAT 会在 1024 处静默截断，最后一个用户名
			// 可能被切一半。这里**刻意不去放大它**——这个列表只是「让你知道
			// 有哪一批人」的线索，账号数（users 列）是准确的 COUNT，
			// 需要逐个核对时按网段去用户列表筛才是正确做法。
			"names":   app.TruncRunesEllipsis(strOf(row, "names"), 500),
			"last_at": strOf(row, "last_at"),
			"reason": "同一网段在 " + app.Itoa(crossRegisterHours) + " 小时内注册了 " +
				app.Itoa(intOfAny(row, "user_n")) + " 个账号",
		})
	}
	return out
}

// crossSegExpr 生成「按网段归并」的 SQL 表达式
//
// ## 为什么在 SQL 里算而不是取出来用 Go 算
//
// 网段归并要把「同一个 /24 的所有地址」映射成同一个字符串。取出来在 Go 里
// 算意味着把窗口内全部日志行搬进内存（高峰期几十万行），而 SQL 里算完
// 只回几十行。
//
// ## 表达式在做什么
//
//	IPv4: 取前 3 段 → "61.170.77"（等价 /24）
//	IPv6: 取前 4 组 → "2001:db8:1:2"（等价 /64）
//
// 用 SUBSTRING_INDEX 而不是 INET_ATON 位运算：位运算在 IPv6 上要写
// 一堆转换，而且 MySQL 5.7 没有 INET6_ATON 的逆运算。字符串截取对
// 「已经是规范化 IP」的数据足够，而 client_ip 由 IPNormalize 保证规范。
//
// ## 已知局限（必须知道）
//
// IPv6 的压缩写法（2001:db8::1）与完整写法（2001:db8:0:0:1:1:1:1）会被
// 算成不同网段。这会让「同一网段」被高估（多个网段数），方向上只会让
// 名单变长、不会漏报——比反过来（漏掉真异常）安全。要彻底解决得在
// 写入时就算好网段存一列，那是另一个量级的改动。
func crossSegExpr(col string) string {
	return `CASE
	          WHEN INSTR(` + col + `, ':') = 0
	            THEN SUBSTRING_INDEX(` + col + `, '.', 3)
	          ELSE SUBSTRING_INDEX(` + col + `, ':', 4)
	        END`
}
