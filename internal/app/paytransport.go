// 支付平台的 HTTP 传输层：签名、发请求、解析统一响应外壳。
//
// ## 为什么从 payclient.go 拆出来（2026-12-05）
//
// payclient.go 加完 app_type 与渠道查询后到 216 行，超 200 行目标线。
// 拆的依据是职责：本文件管的是**一次签名请求怎么发出去、响应外壳怎么拆**，
// payclient.go 管的是**每个业务接口的参数表与字段语义**。
//
// 两者的变更理由完全不同：
//
//	平台传输约定变更（超时、重试、编码、代理） → 改本文件
//	业务接口变更（加参数、改字段名）           → 改 payclient.go
//
// 混在一起时，加一个下单参数要在签名拼串与业务参数表之间来回跳，
// 很容易顺手改坏签名口径——而那种错误在联调时只表现为一个笼统的 40001。
package app

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// postRaw 发一次签名请求，返回 data 段的原始 JSON
//
// 参数放表单而不是 JSON 体：文档明确支持表单，且表单与签名拼串口径一致
// （都按字符串处理），省掉「JSON 数字 600 还是 600.0」这类歧义。
//
// 返回原始 JSON 而不是解析成某个具体结构：调用方（下单 / 查单 / 渠道查询）
// 的 data 段形状各不相同，在这里统一解析会让本函数承担「每个接口的字段定义」
// 这份本不属于传输层的职责。
func (c *PayClient) postRaw(api string, params map[string]string) (json.RawMessage, error) {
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
	return decodePayEnvelope(resp)
}

// decodePayEnvelope 解析平台统一响应外壳，返回 data 段原始 JSON
//
// 与「发请求」分开的理由：平台有三种失败面（HTTP 失败 / 非 JSON / code!=0），
// 它们的处理完全独立于「怎么发」。混在一起时本文件会同时承担传输与协议解析，
// 一旦要加日志或重试就得改到协议代码。
func decodePayEnvelope(resp *http.Response) (json.RawMessage, error) {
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
	return shell.Data, nil
}

// decodePayData 把 data 段解析到调用方给的结构
func decodePayData(raw json.RawMessage, out any) error {
	if len(raw) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return errors.New("支付平台 data 段解析失败")
	}
	return nil
}

// post 发一次签名请求并解析成订单数据（下单 / 查单共用）
func (c *PayClient) post(api string, params map[string]string) (*PayOrderData, error) {
	raw, err := c.postRaw(api, params)
	if err != nil {
		return nil, err
	}
	var data PayOrderData
	if err := decodePayData(raw, &data); err != nil {
		return nil, err
	}
	return &data, nil
}
