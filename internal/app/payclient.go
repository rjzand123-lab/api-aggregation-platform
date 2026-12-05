// 聚合支付平台（pay.yiqion.cn）的 HTTP 客户端：下单与查单。
//
// 平台约定：
//
//	基地址   https://pay.yiqion.cn（**必须 https**，见下方 payBaseURL 注释）
//	接口     POST /api/v1/pay/create、/api/v1/pay/query、/api/v1/pay/refund
//	金额     整数分（6 元 = 600），禁止浮点
//	时间戳   Unix 秒，偏差 > 300 秒即拒
//	响应     {"code":0,"message":"ok","data":{...}}
//
// 签名与 nonce 见 payclientsign.go（跨系统契约，单独成文件便于锁定）。
//
// API Key 的处置（真金白银）：它是身份凭证，等价于密码。因此本文件只从
// settings 读、只在内存里用于签名——不写日志、不进响应体、不进错误信息。
// 平台的 40001 也刻意不区分「密钥不存在」与「签名错」，我们同样不补充。
package app

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

// 平台接口地址与 settings 键名
//
// 必须 https（2026-12-03 实测）：平台对 http 回 301 → https，而 Go 跟随 301
// 时把 POST 降级成 GET 并丢弃请求体 → 每一笔下单都回「仅支持 POST」。
// 单测 TestPayBaseURLIsHTTPS 钉住，详见卡片「在线支付对接（协议与契约）」。
const (
	payBaseURL    = "https://pay.yiqion.cn"
	payCreateAPI  = payBaseURL + "/api/v1/pay/create"
	payQueryAPI   = payBaseURL + "/api/v1/pay/query"
	payChannelsAPI = payBaseURL + "/api/v1/pay/channels"

	// SettingPayBizLine 商户号
	SettingPayBizLine = "pay_biz_line"
	// SettingPayAPIKey 签名密钥（敏感：不落日志、不回前端）
	SettingPayAPIKey = "pay_api_key"
)

// payHTTPTimeout 平台调用超时
//
// 取值理由：下单/查单都发生在「用户在等二维码」或「回调里同步确认」的场景，
// 超过 10 秒用户早已放弃、平台回调也快超时；宁可失败让前端重试，
// 也不要挂住一个连接占用连接池。
const payHTTPTimeout = 10 * time.Second

// PayAPIError 平台返回的业务错误（只保留 code/message，不含原始响应体）
type PayAPIError struct {
	Code int
	Msg  string
}

func (e *PayAPIError) Error() string {
	return "支付平台返回错误 code=" + strconv.Itoa(e.Code) + " message=" + e.Msg
}

// PayClient 平台客户端（商户号与密钥在构造时注入，避免每次调用重复读库）
type PayClient struct {
	BizLine string
	APIKey  string
	// PayType 支付方式（alipay / wechat / alipayhk / alipayglobal）
	PayType string
	HTTP    *http.Client
}

// NewPayClient 从 settings 读商户号与密钥构造客户端
//
// 未配置时返回错误而不是零值客户端：零值客户端发出去的请求必然 40001，
// 那种「能编译、能上线、每次支付都失败」的状态最难排查，不如入口就拒绝。
func (a *App) NewPayClient() (*PayClient, error) {
	biz := strings.TrimSpace(a.SettingGet(SettingPayBizLine, ""))
	key := strings.TrimSpace(a.SettingGet(SettingPayAPIKey, ""))
	if biz == "" || key == "" {
		return nil, payUserErr("在线支付未配置，请联系管理员")
	}
	return &PayClient{
		BizLine: biz, APIKey: key,
		PayType: a.payTypeSetting(),
		HTTP:    &http.Client{Timeout: payHTTPTimeout},
	}, nil
}

// PayCreateReq 下单入参
type PayCreateReq struct {
	OutTradeNo string
	Amount     int // 分
	Subject    string
	UserID     int
	NotifyURL  string
	// AppType 付款人设备：pc / mobile（空 = 不传，维持平台原有选路）
	//
	// ## 为什么必须由我们传
	//
	// 下单是服务端到服务端调用，那时只有我们的服务器在跟平台通信，平台拿不到
	// 最终付款人的设备信息。只有我们的页面知道用户用电脑还是手机。
	//
	// ## 为什么必须区分
	//
	// 支付宝的「电脑网站支付」与「手机网站支付」是两个独立签约的产品。
	// 电脑上用手机网站支付，收银台打不开；手机上用电脑网站支付，页面无法操作。
	// **两种都不报错**，只表现为支付成功率莫名下跌——所以这个字段宁可空着
	// （维持原行为）也不要猜。
	AppType string
}

// CreateOrder 创建支付单，返回平台单号与支付内容串（pay_url）
func (c *PayClient) CreateOrder(req PayCreateReq) (*PayOrderData, error) {
	params := map[string]string{
		"out_trade_no": req.OutTradeNo,
		"amount":       strconv.Itoa(req.Amount),
		"subject":      req.Subject,
		// pay_type 显式传（平台不传时会静默回落，跨境单可能被国内渠道接走）
		"pay_type": c.PayType,
	}
	// user_id / notify_url / app_type 是可选参数：为空就不写进参数表，
	// 显式不写比传空串更贴合「可选」语义（也少一次「空值是否被排除」的推理）
	if req.UserID > 0 {
		params["user_id"] = strconv.Itoa(req.UserID)
	}
	if req.NotifyURL != "" {
		params["notify_url"] = req.NotifyURL
	}
	// app_type 只在合法取值时才传：平台对不认识的值会直接拒单，
	// 而「不传」是文档明确允许的（维持原有选路），比传一个脏值安全
	if req.AppType == AppTypePC || req.AppType == AppTypeMobile {
		params["app_type"] = req.AppType
	}
	return c.post(payCreateAPI, params)
}

// QueryOrder 按我方订单号查单（对账用：钱到没到只认它）
func (c *PayClient) QueryOrder(outTradeNo string) (*PayOrderData, error) {
	return c.post(payQueryAPI, map[string]string{"out_trade_no": outTradeNo})
}