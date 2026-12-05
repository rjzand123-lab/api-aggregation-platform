// 支付方式与「付款人入口」的地址构造（paypage.go，2026-12-03）。
//
// 从 payclient.go 拆出：那边加完 pay_type 后 238 行，逼近 240 死线。
// 拆分依据是职责——payclient.go 管「怎么跟平台发一次签名请求」（传输 +
// 协议解析），本文件管「这笔单该用哪种支付方式、付款人该打开哪个地址」。
//
// ## 为什么不把 pay_url 直接给用户当链接
//
// 平台文档 4.1 明确写 pay_url 是「支付内容串，**不是可跳转网址**」，
// 详细说明二章列出各渠道形态：
//
//	支付宝当面付      https://qr.alipay.com/... 内容串（需自行渲染二维码）
//	微信 Native       weixin:// 协议（浏览器打不开）
//	电脑/手机网站支付  带签名的跳转网址
//
// 也就是说「当链接用」只对部分渠道成立。而平台支付页 /pay/{order_no}
// 按设备给对应入口（电脑显示二维码供手机扫、手机显示直接打开按钮），
// 两种设备都能付——文档把它列为「推荐给付款人」的入口。
package app

import (
	"net/url"
	"strings"
)

// SettingPayType 支付方式：alipay / wechat / alipayhk / alipayglobal
const SettingPayType = "pay_type"

// payDefaultType 未配置时的支付方式
//
// 平台在**不传** pay_type 时按 alipay→wechat→alipayhk→alipayglobal 回落，
// 文档明确说「新接入请显式指定」：否则跨境订单可能被国内渠道接走，
// 用户看到的是不认识的收银台。这里显式给一个默认值，把它变成可配置项
// 而不是「由平台替我们决定」。
const payDefaultType = "alipay"

// payPageAPI 平台支付页
const payPageAPI = payBaseURL + "/pay/"

// payTypes 平台接受的四种支付方式（文档 4.1 的取值表）
var payTypes = map[string]bool{
	"alipay": true, "wechat": true, "alipayhk": true, "alipayglobal": true,
}

// PayTypeValid 是否是平台支持的支付方式
//
// 导出给 httpsrv 用：用户在下单时可以自己选支付方式，那个值来自前端、
// 属于不可信输入。校验必须与这里同一份取值表，否则「前端放行、平台拒单」
// 会让用户看到一句笼统的「下单失败」。
func PayTypeValid(v string) bool { return payTypes[v] }

// PayTypeOrDefault 用户选了就用选的，没选（或选了个不认识的）用配置默认值
//
// 为什么不认识的退回默认值而不是报错：调用方已经用 PayTypeValid 挡过一次，
// 走到这里还非法只可能是内部传参出错。此时「用默认渠道下单」至少能付，
// 而报错会让一个配错字符把整条支付链路停掉。
func (a *App) PayTypeOrDefault(v string) string {
	if payTypes[v] {
		return v
	}
	return a.payTypeSetting()
}

// payTypeSetting 读支付方式配置，只接受平台文档列出的四个值
//
// 传了不认识的值平台会返回 40004（文档 4.1：**不会**静默回落）。与其让
// 每一笔下单都撞那个错，不如在读取时就退回默认值——配错一个字符不该
// 让整个在线支付瘫掉，而「用默认渠道下单」至少是能付的。
func (a *App) payTypeSetting() string {
	v := strings.TrimSpace(a.SettingGet(SettingPayType, ""))
	if payTypes[v] {
		return v
	}
	return payDefaultType
}

// PayPageURL 由平台单号拼出支付页地址；平台单号为空时返回空串
//
// 用平台单号（order_no）而不是我方单号：支付页路径就是 /pay/{order_no}。
// 空串返回空而不是拼出 /pay/ —— 前端据此退回 pay_url 兜底展示。
func PayPageURL(orderNo string) string {
	orderNo = strings.TrimSpace(orderNo)
	if orderNo == "" {
		return ""
	}
	return payPageAPI + url.PathEscape(orderNo)
}
