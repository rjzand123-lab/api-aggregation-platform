// 订单表的历史清理：只保留已支付，清掉未支付与未知状态。
//
// ## 需求原话
//
// 「新增一个清理功能，目的就是为了把那些要么直接全部清理记录，要么就是把
// 未知复位的给它清理掉，只保留支付的，因为好像我们没有做翻页那一种，
// 导致它的内容会一直堆积无限延伸」
//
// ## 为什么订单表必须清
//
// pay_orders 每建一次单就是一行，而**绝大多数单永远不会支付**：用户点开
// 收银台又关掉、比价、误触，都会留下一行 CLOSED。真实比例可以看生产库：
// 25 行里 23 行从未支付。这些行对账时毫无价值（没收过钱），却会让
// 订单列表、导出、按状态统计全部变慢，且随时间无限增长。
//
// ## 铁律：PAID 永不删除
//
// 这是本文件唯一不可妥协的约束。已支付的单是**钱的凭据**：
//
//	· 用户来对账「我付过这 1 块钱」时，它是唯一能证明的记录
//	· 退款、客诉、税务核对都要回溯它
//	· 它的 deliver_state 还决定「要不要补发」（FAILED/PARTIAL 需人工）
//
// 所以删除条件里同时写死两道：状态**不是** PAID、且发货状态为空。
// 后者是冗余保护——一条 PAID 单即便状态字段被改脏，只要它还带着
// 发货标记（DELIVERED/FAILED/PARTIAL）就仍然删不掉。
//
// ## 为什么「未知状态」也要清
//
// 状态值来自旧版本代码与人工改库，出现过 PAYING 这类中间态，也出现过
// 订单 889 那种「status=PAID 但 paid_at 为 NULL、order_no 为空、
// pay_amount=0」的脏行——它**不是真实支付**（平台从未生成收银台）。
// 但注意：889 的状态字面就是 PAID，按「只删非 PAID」它会被保留。
// 这是刻意的取舍：宁可留一条脏行等人工处理，也绝不冒删掉真实凭据的风险。
// 脏行的识别与告警由 paydeliver_audit.go 负责，不在清理里做。
package app

import "log"

// 订单保留期配置键与默认值
//
// 与日志保留期（logretention.go）同一套语义：管理员可在系统设置里改，
// 越界回落默认值。默认 30 天比日志的 7 天长——订单是交易凭据，
// 未支付的单也可能在一周内被用户回头找（「我刚才那笔怎么没了」）。
const (
	// SettingPayOrderRetainDays 未支付订单保留天数
	SettingPayOrderRetainDays = "pay_order_retain_days"
	// DefaultPayOrderRetainDays 默认保留 30 天
	DefaultPayOrderRetainDays = 30
)

// PayOrderRetainDays 当前生效的未支付订单保留天数
func (a *App) PayOrderRetainDays() int {
	return a.clampRetainDays(a.SettingInt(SettingPayOrderRetainDays, DefaultPayOrderRetainDays))
}

// payOrderPurgeWhere 删除条件：**所有清理路径共用这一处**
//
// 抽成常量而不是各调用点各写一遍：这是唯一保护「已支付凭据」的地方，
// 散落成三份之后，任何一次手滑（少写一个条件、把 <> 写成 =）
// 都会直接删掉真实交易记录，而且删完不可恢复。
//
// 两个条件：
//
//	status <> 'PAID'                    已支付的一律不删（钱的凭据）
//	COALESCE(deliver_state,'') = ''     带发货标记的也不删（冗余保护）
const payOrderPurgeWhere = "status <> 'PAID' AND COALESCE(deliver_state, '') = ''"

// PurgePayOrders 删除超过保留期的未支付订单，返回删除行数
//
// days <= 0 表示「只清未支付、不限时间」——用于运营确认后的一次性收尾。
// 即便如此 PAID 也一行不动：参数控制的是「多旧的未支付单要清」，
// 不是「要不要保留已支付」。
func (a *App) PurgePayOrders(days int) (int64, error) {
	if a == nil || a.DB == nil {
		return 0, nil
	}
	args := []any{}
	where := payOrderPurgeWhere
	if days > 0 {
		cutoff := a.Now().AddDate(0, 0, -days).Format("2006-01-02 15:04:05")
		where += " AND created_at < ?"
		args = append(args, cutoff)
	}
	affected, _, err := a.DB.Exec("DELETE FROM pay_orders WHERE "+where, args...)
	if err != nil {
		log.Printf("订单清理失败（保留 %d 天）：%v", days, err)
		return 0, err
	}
	if affected > 0 {
		log.Printf("订单清理：删除 %d 条未支付订单（保留 %d 天，PAID 全部保留）", affected, days)
	}
	return affected, nil
}

// PurgePayOrdersAllUnpaid 删除**全部**未支付订单（不限时间）
//
// 对应需求里的「要么直接全部清理记录」。PAID 仍然一行不动。
func (a *App) PurgePayOrdersAllUnpaid() (int64, error) {
	return a.PurgePayOrders(0)
}

// PurgePayDeliverOrphans 清理发货记录里「订单已不存在」的孤儿行
//
// ## 为什么这也要清
//
// pay_deliver_records 是发货幂等闸，注释写着「永不自动清理」——那条约束
// 针对的是**还有订单的行**：删掉它们等于拆掉防重复发货的锁。
//
// 但订单被清理（或历史上测试残留）之后，对应的记录就成了纯孤儿：
// 它挡不住任何东西（订单都没了），只会让表无限增长。生产库实测 40 行
// 全部是孤儿（对应订单早已不存在）。
//
// 判据是 NOT EXISTS 而不是先查再删：两步之间订单可能被删/建，
// 单条 SQL 让 MySQL 在同一个读视图里判定。
func (a *App) PurgePayDeliverOrphans() (int64, error) {
	if a == nil || a.DB == nil {
		return 0, nil
	}
	affected, _, err := a.DB.Exec(
		"DELETE r FROM pay_deliver_records r " +
			"LEFT JOIN pay_orders o ON o.out_trade_no = r.out_trade_no " +
			"WHERE o.id IS NULL")
	if err != nil {
		log.Printf("发货记录孤儿清理失败：%v", err)
		return 0, err
	}
	if affected > 0 {
		log.Printf("发货记录孤儿清理：删除 %d 条（对应订单已不存在）", affected)
	}
	return affected, nil
}

// PayOrderPurgeStats 清理前的现状统计（给管理端「清理」弹窗展示）
//
// 先让人看见「将删多少、保留多少」再动手：删除不可恢复，
// 一个只有「清理」按钮、没有数字的界面，等于让人闭眼按。
func (a *App) PayOrderPurgeStats(days int) map[string]any {
	out := map[string]any{"paid": 0, "unpaid": 0, "will_delete": 0, "orphan_records": 0}
	if a == nil || a.DB == nil {
		return out
	}
	if row, err := a.DB.QueryRow(
		"SELECT COUNT(*) c FROM pay_orders WHERE status = ?", PayStatusPaid); err == nil {
		out["paid"] = intOf(row, "c")
	}
	if row, err := a.DB.QueryRow(
		"SELECT COUNT(*) c FROM pay_orders WHERE " + payOrderPurgeWhere); err == nil {
		out["unpaid"] = intOf(row, "c")
	}
	// 按保留期算「这次会删多少」：与真正执行的 WHERE 完全同源，
	// 否则弹窗说 10 条、实际删 100 条，是最坏的那种「数字对不上」。
	where := payOrderPurgeWhere
	args := []any{}
	if days > 0 {
		where += " AND created_at < ?"
		args = append(args, a.Now().AddDate(0, 0, -days).Format("2006-01-02 15:04:05"))
	}
	if row, err := a.DB.QueryRow("SELECT COUNT(*) c FROM pay_orders WHERE "+where, args...); err == nil {
		out["will_delete"] = intOf(row, "c")
	}
	if row, err := a.DB.QueryRow(
		"SELECT COUNT(*) c FROM pay_deliver_records r " +
			"LEFT JOIN pay_orders o ON o.out_trade_no = r.out_trade_no WHERE o.id IS NULL"); err == nil {
		out["orphan_records"] = intOf(row, "c")
	}
	return out
}

// payOrderPurgeMarkKey 每日订单清理的幂等标记键
const payOrderPurgeMarkKey = "purge:pay_orders"

// maybePurgePayOrders 每日一次清理过期的未支付订单
//
// 与 maybePurgeExpiredLogs 同一套幂等思路（Redis 日期标记 + 成功后写标记）。
// 单独一个标记键而不是并进日志清理：两者的保留期配置不同，
// 共用一个标记会让「改了订单保留期」当天不生效。
func (s *workerTasks) maybePurgePayOrders() error {
	today := s.app.Now().Format("2006-01-02")
	if v, err := s.app.Redis.Get(payOrderPurgeMarkKey); err == nil && v == today {
		return nil // 今天已清理过
	}
	n, err := s.app.PurgePayOrders(s.app.PayOrderRetainDays())
	if err != nil {
		// 失败不写标记：下一轮 tick 重试，不让过期数据再积压一天
		return err
	}
	// 订单删掉之后，对应的发货记录就成了孤儿；顺手清一次。
	// 必须排在订单清理**之后**：先清孤儿会漏掉「本轮刚删掉的订单」那批。
	if _, oerr := s.app.PurgePayDeliverOrphans(); oerr != nil {
		return oerr
	}
	s.app.Redis.SetEX(payOrderPurgeMarkKey, 25*3600, today)
	if n > 0 {
		log.Printf("订单过期清理完成：删除 %d 条未支付订单", n)
	}
	return nil
}
