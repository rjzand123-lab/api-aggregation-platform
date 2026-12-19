// 管理端卡密路由：生成、列表、作废、删除。
//
// 从 admincore.go 拆出（原 adminRedeem 单函数 195 行、admincore.go 2076 行，均超硬上限）。
package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
	"strings"
)

func (s *Server) adminRedeem(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "redeem_list":
		s.adminRedeemRedeemList(w, r)
	case "redeem_create":
		s.adminRedeemRedeemCreate(w, r)
	case "redeem_void":
		s.adminRedeemRedeemVoid(w, r)
	case "redeem_delete":
		s.adminRedeemRedeemDelete(w, r)
	}
}

// adminRedeemRedeemList redeem_list 路由分支（从 adminRedeem 拆出）
func (s *Server) adminRedeemRedeemList(w http.ResponseWriter, r *http.Request) {
	rows, _ := s.App.DB.Query(
		`SELECT r.id, r.code, r.amount, r.kind, r.batch_no, r.status, r.used_by, r.used_at,
		        r.used_ip, r.created_at, r.grant_expire_days, u.username
		 FROM redeem_codes r LEFT JOIN users u ON u.id = r.used_by
		 ORDER BY r.id DESC LIMIT 200`)
	list := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		list = append(list, map[string]any{
			"id":       appInt(row, "id"),
			"code":     strOf(row, "code"),
			"amount":   floatOfAny(row["amount"]),
			"kind":     appInt(row, "kind"),
			"batch_no": strOf(row, "batch_no"),
			"status":   appInt(row, "status"),
			"used_by":  app.IntPtrOf(row, "used_by"),
			"username": strOf(row, "username"),
			// 前端 admin-redeem.js 读的是 used_by_name 渲染「兑换者」列：
			// 只给 username 的话那一列永远显示「—」（前后端字段名错配）。
			"used_by_name": strOf(row, "username"),
			"used_at":      strOf(row, "used_at"),
			"used_ip":      strOf(row, "used_ip"),
			"created_at":   strOf(row, "created_at"),
			// 赠送有效期天数：前端在「计入」列后展示，便于核对这批卡什么时候过期
			"grant_expire_days": appInt(row, "grant_expire_days"),
		})
	}
	// 契约对齐 PHP redeem.php：前端 admin-redeem.js 读 d.codes / d.page / d.pages / d.stat
	// 并按 stat 渲染「已用/未用」统计，缺这些字段分页器与统计都失效。
	statRows, _ := s.App.DB.Query(
		`SELECT status, COUNT(*) n, COALESCE(SUM(amount),0) s
		 FROM redeem_codes GROUP BY status`)
	stat := []map[string]any{}
	for _, x := range statRows {
		stat = append(stat, map[string]any{
			"status": appInt(x, "status"),
			"n":      appInt(x, "n"),
			"s":      floatOfAny(x["s"]),
		})
	}
	totalCnt := 0
	if row, err := s.App.DB.QueryRow("SELECT COUNT(*) c FROM redeem_codes"); err == nil {
		totalCnt = intOfAny(row, "c")
	}
	per := 50
	pages := (totalCnt + per - 1) / per
	if pages < 1 {
		pages = 1
	}
	page := app.MaxInt(1, app.AtoiSafe(r.URL.Query().Get("page")))
	if page > pages {
		page = pages
	}
	apiOK(w, map[string]any{
		"codes": list,
		"total": totalCnt,
		"page":  page,
		"pages": pages,
		"stat":  stat,
	})
}

// adminRedeemRedeemCreate redeem_create 路由分支（从 adminRedeem 拆出）
func (s *Server) adminRedeemRedeemCreate(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)
	amount := floatOfAny(body["amount"])
	if amount <= 0 {
		apiErr(w, "金额必须大于 0", 400)
		return
	}
	// 上限 50000 元：与自助充值的 ValidatePayAmount（1 ~ 50000 元）同一口径，
	// 否则一次可生成 100 张面额任意大的卡密，兑换即凭空入账。
	if amount > 50000 {
		apiErr(w, "金额不能超过 50000 元", 400)
		return
	}
	count := app.MaxInt(1, appInt(body, "count"))
	if count > 100 {
		count = 100
	}
	// 1=赠送额度 0=充值额度。
	// 必须白名单：下游 redeem_part2.go 只按 kind==1 二分，其余任意整数
	// （7、-3 之类）都会被当成「充值额度」入账，与管理员预期相反。
	kind := appInt(body, "kind")
	if kind != 0 && kind != 1 {
		apiErr(w, "卡密类型只能是 0（充值额度）或 1（赠送额度）", 400)
		return
	}
	// 赠送金额有效期（仅 kind=1 有意义）
// 详细决策记录已移入知识库与提交说明。
	expireDays := 7 // 默认 7 天（需求指定）
	if kind == 1 {
		if _, ok := body["expire_days"]; ok {
			expireDays = appInt(body, "expire_days")
		} else if _, ok := body["expire_value"]; ok {
			unit := strings.TrimSpace(strOf(body, "expire_unit"))
			expireDays = redeemExpireDaysToUnitDays(appInt(body, "expire_value"), unit)
		}
		if expireDays < 0 {
			expireDays = 0
		}
		if expireDays > 3650 {
			expireDays = 3650
		}
	}
	// 批次号：一次创建的所有码共享同一个批次，便于日后按批作废/对账。
	// 表里 batch_no 列早就存在，但此前插入时没写，导致前端显示 undefined。
	batchNo := strings.ToUpper(randomHex(16))
	codes := make([]string, 0, count)
	for i := 0; i < count; i++ {
		code := strings.ToUpper(randomHex(16))
		if _, _, err := s.App.DB.Exec(
			"INSERT INTO redeem_codes (code, amount, kind, batch_no, status, grant_expire_days) VALUES (?,?,?,?,0,?)",
			code, amount, kind, batchNo, expireDays); err != nil {
			continue
		}
		codes = append(codes, code)
	}
	// 返回 amount / batch_no：前端 admin-redeem.js 的 showCodes() 要显示
	// 「已生成 N 张 · ¥金额」与批次号，缺这两个字段会显示 ¥undefined。
	apiOK(w, map[string]any{
		"codes":             codes,
		"count":             len(codes),
		"amount":            amount,
		"batch_no":          batchNo,
		"kind":              kind,
		"grant_expire_days": expireDays,
	})
}

// adminRedeemRedeemVoid redeem_void 路由分支（从 adminRedeem 拆出）
func (s *Server) adminRedeemRedeemVoid(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)
	id := appInt(body, "id")
	// 只能作废未使用的卡密
	affected, _, err := s.App.DB.Exec(
		"UPDATE redeem_codes SET status = 2 WHERE id = ? AND status = 0", id)
	if err != nil || affected == 0 {
		apiErr(w, "卡密不存在或已被使用", 400)
		return
	}
	apiOK(w, map[string]any{})
}

// ---- 合并自 adminredeem_part2.go ----

// 本文件由 adminredeem.go 按职责拆分而来（原文件超 200 行硬上限）。

// adminRedeemRedeemDelete redeem_delete 路由分支（从 adminRedeem 拆出）
func (s *Server) adminRedeemRedeemDelete(w http.ResponseWriter, r *http.Request) {
	// 批量删除卡密记录（2026-11-24）
// 详细决策记录已移入知识库与提交说明。
	body, _ := decodeJSONBody(r)
	rawIDs, _ := body["ids"].([]any)
	ids := make([]int, 0, len(rawIDs))
	for _, v := range rawIDs {
		if n := intOfAny(map[string]any{"v": v}, "v"); n > 0 {
			ids = append(ids, n)
		}
	}
	if len(ids) == 0 {
		apiErr(w, "请选择要删除的卡密", 400)
		return
	}
	// 上限保护：一次最多 500 条，避免误传超大数组把连接占死
	if len(ids) > 500 {
		apiErr(w, "一次最多删除 500 条", 400)
		return
	}
	// 逐条统计（用于回显「删了几条、其中几条已用」），并参数化拼接 IN
	placeholders := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		placeholders[i] = "?"
		args[i] = id
	}
	// 先数一下将要删掉多少已使用的（仅用于返回信息，不影响行为）
	usedCnt := 0
	if row, err := s.App.DB.QueryRow(
		"SELECT COUNT(*) c FROM redeem_codes WHERE status = 1 AND id IN ("+
			strings.Join(placeholders, ",")+")", args...); err == nil {
		usedCnt = intOfAny(row, "c")
	}
	res, _, err := s.App.DB.Exec(
		"DELETE FROM redeem_codes WHERE id IN ("+strings.Join(placeholders, ",")+")", args...)
	if err != nil {
		apiErr(w, "删除失败", 500)
		return
	}
	apiOK(w, map[string]any{
		"deleted": res,
		"used":    usedCnt,
		"note":    "已使用的卡密仅删除记录，余额与流水不回退",
	})
}
