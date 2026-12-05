// 平台响应体（下单 / 查单 / 退款）的数据结构定义。
//
// ## 为什么从 payclient.go 拆出来（2026-12-05）
//
// payclient.go 加完 can_pay / expired 后到 213 行，超 200 行目标线。
// 拆的依据是职责而不是行数：payclient.go 管的是**怎么发一次签名请求**
// （拼参数、打 HTTP、解析外壳），本文件管的是**对方返回的字段叫什么**。
//
// 两者的变更理由完全不同：
//
//	平台契约变更（加字段、改字段名） → 改本文件
//	传输方式变更（超时、重试、代理） → 改 payclient.go
//
// 混在一起时，改一个字段名要在 HTTP 调用与结构定义之间来回跳，
// 很容易顺手改到别的东西——而这里的每个字段都对应真金白银。
package app

import "encoding/json"

// payResponse 平台统一响应外壳
//
// 所有接口都是 {code, message, data}：code=0 才是成功，非 0 一律是业务错误
// （错误码表见平台文档「八、错误码」，我方只透传 code/message，见 decodePayResponse）。
type payResponse struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

// PayOrderData 下单 / 查单的 data 段
//
// 两个接口字段不完全一致，共用一个结构并按需读：
//
//	create: order_no / out_trade_no / amount / status / pay_url / expire_at
//	        / expired / can_pay
//	query:  order_no / out_trade_no / amount / status / channel
//	        / channel_trade_no / paid_at / expire_at / expired / can_pay
type PayOrderData struct {
	OrderNo        string `json:"order_no"`
	OutTradeNo     string `json:"out_trade_no"`
	Amount         int    `json:"amount"` // 分
	Status         string `json:"status"`
	PayURL         string `json:"pay_url"`
	ExpireAt       string `json:"expire_at"`
	Channel        string `json:"channel"`
	ChannelTradeNo string `json:"channel_trade_no"`
	PaidAt         string `json:"paid_at"`
	// CanPay 平台算好的「现在还能不能付」（文档 4.1 / 4.2）
	//
	// 用指针而不是 bool：零值 false 与「平台没返回这个字段」无法区分，
	// 而两者结论完全相反——旧平台版本不返回它时若按 false 处理，所有订单
	// 都会变成「不可支付」，而用户拿到的二维码其实能扫。nil = 未知，
	// 由调用方按旧行为（当作可付）处理。
	//
	// 为什么必须用平台给的结论，而不是自己拿 expire_at 比本地时间：
	// 平台关单任务每分钟才巡检一次，刚过 expire_at 的那几十秒 status 仍是
	// CREATED；且 expired 对已支付/已关闭订单恒为 false（那些状态不存在
	// 「过期」），拿 !expired 判断会把已付款的单判成还能付。
	CanPay *bool `json:"can_pay"`
	// Expired 是否已过 expire_at（已支付/已关闭/已退款恒为 false）
	Expired *bool `json:"expired"`
}
