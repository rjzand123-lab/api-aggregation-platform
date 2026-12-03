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
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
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
	payBaseURL   = "https://pay.yiqion.cn"
	payCreateAPI = payBaseURL + "/api/v1/pay/create"
	payQueryAPI  = payBaseURL + "/api/v1/pay/query"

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

// payResponse 平台统一响应外壳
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
//	query:  order_no / out_trade_no / amount / status / channel / channel_trade_no / paid_at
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

// post 发一次签名请求并解析统一响应
//
// 参数放表单而不是 JSON 体：文档明确支持表单，且表单与签名拼串口径一致
// （都按字符串处理），省掉「JSON 数字 600 还是 600.0」这类歧义。
func (c *PayClient) post(api string, params map[string]string) (*PayOrderData, error) {
	params["biz_line"] = c.BizLine
	params["timestamp"] = strconv.FormatInt(time.Now().Unix(), 10)
	nonce, err := PayNonce()
	if err != nil {
		return nil, err
	}
	params["nonce"] = nonce
	params["sign"] = Sign(params, c.APIKey)

	form := url.Values{}
	for k, v := range params {
		form.Set(k, v)
	}
	resp, err := c.HTTP.PostForm(api, form)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return decodePayResponse(resp)
}

// decodePayResponse 解析平台统一响应外壳
//
// 与「发请求」分开的理由：平台有三种失败面（HTTP 失败 / 非 JSON / code!=0），
// 它们的处理完全独立于「怎么发」。混在一起时 post 会同时承担传输与协议解析，
// 一旦要加日志或重试就得改到协议代码。
func decodePayResponse(resp *http.Response) (*PayOrderData, error) {
	// 响应体上限：正常响应不到 1 KiB，64 KiB 足够，也防被超大响应拖垮
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return nil, err
	}
	var shell payResponse
	if err := json.Unmarshal(raw, &shell); err != nil {
		return nil, errors.New("支付平台响应不是合法 JSON")
	}
	if shell.Code != 0 {
		// 只回传平台的 code/message：原始响应体可能含内部字段，不外泄
		return nil, &PayAPIError{Code: shell.Code, Msg: shell.Message}
	}
	var data PayOrderData
	if len(shell.Data) > 0 {
		if err := json.Unmarshal(shell.Data, &data); err != nil {
			return nil, errors.New("支付平台 data 段解析失败")
		}
	}
	return &data, nil
}

// PayCreateReq 下单入参
type PayCreateReq struct {
	OutTradeNo string
	Amount     int // 分
	Subject    string
	UserID     int
	NotifyURL  string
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
	// user_id / notify_url 是可选参数：为空就不写进参数表，
	// 显式不写比传空串更贴合「可选」语义（也少一次「空值是否被排除」的推理）
	if req.UserID > 0 {
		params["user_id"] = strconv.Itoa(req.UserID)
	}
	if req.NotifyURL != "" {
		params["notify_url"] = req.NotifyURL
	}
	return c.post(payCreateAPI, params)
}

// QueryOrder 按我方订单号查单（对账用：钱到没到只认它）
func (c *PayClient) QueryOrder(outTradeNo string) (*PayOrderData, error) {
	return c.post(payQueryAPI, map[string]string{"out_trade_no": outTradeNo})
}
