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
	// JSAPI 微信内浏览器的调起参数（2026-12-05 新增）
	//
	// 只有下单时传了 openid 才会有这个对象，此时 pay_url **恒为空串**——
	// 没有可扫的码。前端必须把它原样交给 WeixinJSBridge，不能当二维码渲染，
	// 也不能改字段名大小写（改成 appid 就调不起来，且没有任何错误提示）。
	//
	// 用指针：nil = 不是 JSAPI 单，与「JSAPI 单但字段为空」要能区分。
	JSAPI *PayJSAPIParams `json:"jsapi"`
}

// PayJSAPIParams 微信 JSAPI 调起参数
//
// 字段名与微信完全一致（驼峰 + 大小写敏感），因此这里的 json tag 一个字母
// 都不能改：前端是原样透传给 WeixinJSBridge 的，改了就调不起来。
// 平台已经把 paySign 算好了（需要商户私钥），我方不参与签名。
type PayJSAPIParams struct {
	AppID     string `json:"appId"`
	TimeStamp string `json:"timeStamp"`
	NonceStr  string `json:"nonceStr"`
	Package   string `json:"package"`
	SignType  string `json:"signType"`
	PaySign   string `json:"paySign"`
}

// PayChannelsData /api/v1/pay/channels 的 data 段（2026-12-05 新增接口）
//
// 这个接口回答两个问题：**现在能用哪些支付方式**、**每种方式能收多大金额**。
// 与下单接口不同，它不含任何凭据与通道标识——只到「支付方式 + 产品」这一层。
type PayChannelsData struct {
	Channels []PayChannel `json:"channels"`
}

// PayChannel 一种支付方式（alipay / wechat / …）
type PayChannel struct {
	PayType string `json:"pay_type"`
	Name    string `json:"name"`
	// Available 该支付方式现在能不能用。false 就别展示这个选项
	Available bool `json:"available"`
	// Limits 该方式的金额区间（多段，见 PayLimit）
	Limits []PayLimit `json:"limits"`
	// Products 按产品（含付款设备）的明细
	//
	// 为什么必须看它而不是只看 Available：支付宝的「电脑网站支付」与
	// 「手机网站支付」是两个独立签约的产品。只勾了手机产品的通道，
	// 用户在电脑上根本付不了——只看顶层 available 会在电脑上摆一个
	// 点了没反应的按钮。
	Products []PayProduct `json:"products"`
}

// PayProduct 一个支付产品（同一支付方式下的具体签约产品）
type PayProduct struct {
	// Product 产品标识，下单时作为 app_type 的值（page / wap / native …）
	Product string `json:"product"`
	Name    string `json:"name"`
	// Device 面向的付款设备：pc / mobile / **空**（与设备无关，如扫码）
	//
	// 空不是「全部」，是「不区分设备」——扫码支付电脑和手机扫的是同一个码。
	// 把它当成 all 去做特殊判断反而会误判。
	Device string `json:"device"`
	// Available 该产品当前能不能用。未被任何通道勾选的产品也会出现，但为 false
	Available bool `json:"available"`
	// Limits 该产品**自己的**金额区间，不与其它产品混算
	//
	// 这是最容易用错的地方：顶层是 1~500 元、手机产品只有 1~200 元时，
	// 只看顶层就会在手机上放行 300 元的单，用户付款失败。
	Limits []PayLimit `json:"limits"`
}

// PayLimit 一段金额区间（单位：分）
//
// 多段而不是一个范围：同一支付方式下可能并存多条通道，各有限额，
// 平台返回的是**真实可收区间**的并集。中间若有一段没人收，就不会出现在
// 列表里——所以判断「这个金额能不能付」必须落在**某一段**内，
// 不能只取最小值和最大值拼成一个连续区间（那会凭空造出谁都收不了的段）。
type PayLimit struct {
	// Min / Max 为 0 表示该端不限
	Min int `json:"min"`
	Max int `json:"max"`
}

// Covers 判断金额（分）是否落在该区间内
//
// 0 表示不限（文档 4.5：min/max 为 0 表示该端不限）。
func (l PayLimit) Covers(amountFen int) bool {
	if l.Min > 0 && amountFen < l.Min {
		return false
	}
	if l.Max > 0 && amountFen > l.Max {
		return false
	}
	return true
}
