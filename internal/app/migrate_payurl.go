// pay_orders.pay_url 扩容：varchar(500) → varchar(2048)（2026-12-04）
//
// 事故背景：用户充值下单时平台已成功建单并返回支付宝完整收银台 URL，
// 但回填订单报 "Data too long for column 'pay_url'"，前端只收到一句
// 「下单失败，请稍后重试」，而平台侧单已生成——用户重试会再建一单。
//
// 为什么 500 不够：收银台 URL 含订单号、金额、商品标题、回调地址、
// 通道参数与签名。实测 29 个汉字标题时已达 1104 字符；标题上限 60 字，
// 更长的标题/编码后轻松超过 1500，因此不能靠「再加大到 1000」解决。
//
// 为什么是 varchar(2048) 而不是 TEXT：MySQL 5.7 的 TEXT/BLOB 列**不能有
// 默认值**，而现有 INSERT 依赖 pay_url 的 NOT NULL DEFAULT ”。改 TEXT
// 必须同时改所有 INSERT 显式给值，风险面无谓扩大；2048 在 utf8mb4 下
// 索引限制之外（本列不建索引），行内空间也足够（该表没有其它大列）。
//
// 幂等：先查 information_schema 的 DATA_TYPE 与 CHARACTER_MAXIMUM_LENGTH，
// 已是 varchar(>=2048) 或 text 系列则跳过；查询失败按「需要修正」处理，
// 由 MODIFY 的幂等性兜底（同 columnExists 的取舍：漏改会让支付持续失败，
// 多执行一次 MODIFY 只是重建表，代价可接受）。
package app

import "log"

// payURLRequiredLen pay_url 需要容纳的最小字符数
const payURLRequiredLen = 2048

// fixPayURLLength 确保 pay_url 至少能容纳 payURLRequiredLen 个字符。
//
// 返回 true 表示目标状态已达成（本来就够 或 改成功），false 表示失败，
// 由调用方计入迁移失败数，使 schema 版本标记不推进、下次启动重试。
func (a *App) fixPayURLLength() bool {
	// 注意：**不要**用 tableExists/columnExists 做「不存在就跳过」的前置判断。
	// 它们查不到时返回 false，既可能是真不存在，也可能是查询抖动；若在这里
	// 直接 return true，而其它迁移都成功，failed 仍为 0，版本号照写并推进，
	// 下次启动因版本相同直接返回 —— 这一列就永远不会被扩容（静默漏迁移，
	// 与 columnExists 注释里记录过的事故同形）。
	// 因此只有 information_schema **明确查到**列且长度足够时才跳过；
	// 查不到/查询失败一律执行 MODIFY，让数据库的真实结果决定成败。
	row, err := a.DB.QueryRow(
		`SELECT DATA_TYPE, CHARACTER_MAXIMUM_LENGTH AS max_len
		   FROM information_schema.columns
		  WHERE table_schema = DATABASE() AND table_name = 'pay_orders'
		    AND column_name = 'pay_url'`)
	if err == nil && row != nil {
		dataType := strOf(row, "DATA_TYPE")
		maxLen := intOf(row, "max_len")
		switch dataType {
		case "text", "mediumtext", "longtext", "tinytext", "blob", "mediumblob", "longblob":
			// 已经是大字段，容量足够，无需 MODIFY。
			return true
		default:
			if maxLen >= payURLRequiredLen {
				return true
			}
		}
	}

	sql := "ALTER TABLE `pay_orders` MODIFY COLUMN `pay_url` " +
		"varchar(2048) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' " +
		"COMMENT '平台支付内容串(支付宝完整收银台URL可超1100字符，500存不下；不保证可跳转)'"
	if _, _, err := a.DB.Exec(sql); err != nil {
		log.Printf("migrate: 扩容 pay_orders.pay_url 到 varchar(%d) 失败（影响：支付下单回填，"+
			"平台单已建但本地存不下支付链接）: %v", payURLRequiredLen, err)
		return false
	}
	log.Printf("migrate: 已将 pay_orders.pay_url 扩容为 varchar(%d)", payURLRequiredLen)
	return true
}
