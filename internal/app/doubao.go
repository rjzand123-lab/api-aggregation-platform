// 豆包（Doubao）网页版反代协议（protocol=doubao）：纯 cookie 认证、私有 JSON 请求体、
// 字节跳动三行帧响应。身份三要素必须同源（UA 带 SamanthaDoubao 后缀、Referer 为 chrome://、
// sec-ch-ua 原样），混搭会触发 710022004 风控。本文件只放凭据与请求头。
package app

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

const (
	// DoubaoChatEndpoint 对话端点（流式与非流式共用）
	DoubaoChatEndpoint = "https://www.doubao.com/chat/completion"
	// DoubaoBriefEndpoint 模型菜单端点
	DoubaoBriefEndpoint = "https://www.doubao.com/alice/slot/action_bar_v3/brief_list"
	// DoubaoBotID 助手 bot id（恒为此值，不随模型变化）
	DoubaoBotID = "7338286299411103781"
	// DoubaoMaxBodyBytes 请求体硬上限：262144 **UTF-8 字节**（不是 token）
	//
	// 超限时上游回 710020202「common invalid param」，与「会话失效」同一个码，
	// 不本地先量字节就无法归因。
	DoubaoMaxBodyBytes = 262144

	// 两种 agent_mode：对话 / 工作任务
	DoubaoAgentModeChat = 2
	DoubaoAgentModeTask = 1
	// mode_id 与 agent_mode 是两套独立取值
	DoubaoModeIDChat = "1"
	DoubaoModeIDTask = "3"
	// need_deep_think：3 开 / 0 关；任务模型沿用抓包形态 10001
	DoubaoDeepThinkOn   = 3
	DoubaoDeepThinkOff  = 0
	DoubaoDeepThinkTask = 10001
)

// DoubaoCredential 豆包凭据（扫码登录后的浏览器会话）
type DoubaoCredential struct {
	Cookie    string            // 拼好的 "k=v; k=v"
	UserAgent string            // 必须带 SamanthaDoubao 后缀
	Referer   string            // chrome://doubao-chat/
	SecChUa   string            // sec-ch-ua 品牌串
	Query     map[string]string // 网页请求指纹里的 query 参数
	MsToken   string            // cookie 里的 msToken，走 URL query
}

// DoubaoParseCredential 解析凭据：接受 JSON 或裸 cookie 串
//
// 裸串形态是为「从浏览器开发者工具直接复制 Cookie 头」准备的，
// 这时身份字段全部回落到内置兜底值。
func DoubaoParseCredential(plain string) *DoubaoCredential {
	plain = strings.TrimSpace(plain)
	if plain == "" || len(plain) > 32768 {
		return nil
	}
	if plain[0] != '{' {
		if !doubaoCookieOK(plain) {
			return nil
		}
		return doubaoFillDefaults(&DoubaoCredential{Cookie: plain})
	}
	var j map[string]any
	if err := json.Unmarshal([]byte(plain), &j); err != nil {
		return nil
	}
	cookie := strings.TrimSpace(firstNonEmptyStr(j, "cookie", "cookies"))
	if !doubaoCookieOK(cookie) {
		return nil
	}
	c := &DoubaoCredential{
		Cookie:    cookie,
		UserAgent: strings.TrimSpace(firstNonEmptyStr(j, "userAgent", "user_agent", "ua")),
		Referer:   strings.TrimSpace(firstNonEmptyStr(j, "referer")),
		SecChUa:   strings.TrimSpace(firstNonEmptyStr(j, "secChUa", "sec_ch_ua")),
		MsToken:   strings.TrimSpace(firstNonEmptyStr(j, "msToken", "ms_token")),
	}
	// query 指纹：只认字符串值。上游要求 query 全是字符串，
	// 数字/布尔一律丢弃而不是转换——转出来的形态可能与网页不一致。
	if q, ok := j["query"].(map[string]any); ok {
		c.Query = make(map[string]string, len(q))
		for k, v := range q {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				c.Query[strings.TrimSpace(k)] = strings.TrimSpace(s)
			}
		}
	}
	return doubaoFillDefaults(c)
}

// doubaoFillDefaults 补身份缺省值
//
// msToken 未单独给出时从 cookie 串里取——它在网页请求里就是 cookie 项，
// 只是发送位置在 URL query 而不是 Cookie 头。
func doubaoFillDefaults(c *DoubaoCredential) *DoubaoCredential {
	// 默认按网页身份：Cookie 来自网页登录，UA/Referer/sec-ch-ua 必须同为网页口径，
	// 与桌面客户端身份（SamanthaDoubao / chrome://）混用会触发风控。
	if c.UserAgent == "" {
		c.UserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 " +
			"(KHTML, like Gecko) Chrome/147.0.0.0 Safari/537.36"
	}
	if c.Referer == "" {
		c.Referer = "https://www.doubao.com/chat/"
	}
	if c.SecChUa == "" {
		c.SecChUa = `"Chromium";v="147", "Not.A/Brand";v="8"`
	}
	if c.MsToken == "" {
		c.MsToken = doubaoCookiePairs(c.Cookie)["msToken"]
	}
	return c
}

// doubaoBuildURL 拼对话地址：固化参数 + 指纹覆盖 + 每次新 web_tab_id + msToken
//
// web_tab_id 必须每次新生成（网页自己也这么做），复用会提高风控概率。
func doubaoBuildURL(cred *DoubaoCredential) string {
	return doubaoBuildQueryURL(DoubaoChatEndpoint, cred)
}

// doubaoBuildQueryURL 给任意豆包端点拼同一套身份 query（对话与菜单共用）
func doubaoBuildQueryURL(endpoint string, cred *DoubaoCredential) string {
	q := url.Values{}
	if cred != nil && len(cred.Query) > 0 {
		// 网页指纹是完整的一套身份：整套替换，不与桌面默认值混搭。
		for k, v := range cred.Query {
			if strings.TrimSpace(v) != "" {
				q.Set(k, v)
			}
		}
	} else {
		for k, v := range doubaoClientParams {
			q.Set(k, v)
		}
		// 设备级参数按凭据现算：写死会让活动类接口按「别人的设备」隔离
		for k, v := range doubaoDeviceParams(cred) {
			if strings.TrimSpace(v) != "" {
				q.Set(k, v)
			}
		}
	}
	q.Set("web_tab_id", doubaoUUID())
	if cred != nil && cred.MsToken != "" {
		q.Set("msToken", cred.MsToken)
	}
	return endpoint + "?" + q.Encode()
}

// doubaoHeaders 上游请求头。身份三要素（UA / Referer / sec-ch-ua）必须同为网页口径，
// 与凭据里的浏览器指纹整套一致；值含引号与逗号，不可 trim/转义。
func doubaoHeaders(cred *DoubaoCredential) []HeaderKV {
	headers := []HeaderKV{
		{"User-Agent", cred.UserAgent},
		{"Referer", cred.Referer},
		{"Accept", "*/*"},
		{"Accept-Language", "zh-CN,zh;q=0.9"},
		{"sec-ch-ua", cred.SecChUa},
		{"sec-ch-ua-mobile", "?0"},
		{"sec-ch-ua-platform", `"Windows"`},
		{"sec-fetch-dest", "empty"},
		{"sec-fetch-mode", "cors"},
		{"sec-fetch-site", "same-origin"},
		{"agw-js-conv", "str"},
		{"x-flow-trace", randomHex(32) + randomHex(32) + "-01"},
		// 字面量字符串 "undefined"：上游要的就是这个值，不是占位符，
		// 省略或置空都会让上游少发一路事件。
		{"last-event-id", "undefined"},
		{"Cookie", cred.Cookie},
		{"Content-Type", "application/json"},
	}
	if csrf := strings.TrimSpace(doubaoCookiePairs(cred.Cookie)["passport_csrf_token"]); csrf != "" {
		headers = append(headers, HeaderKV{"x-tt-passport-csrf-token", csrf})
	}
	return headers
}

// DoubaoCredentialError 凭据完整性校验（供管理端「账号行测试」用）
func DoubaoCredentialError(plain string) string {
	if strings.TrimSpace(plain) == "" {
		return "该行还没有填写凭据"
	}
	if DoubaoParseCredential(plain) == nil {
		return fmt.Sprintf("豆包凭据不完整：缺少必需 cookie（%s）。请在豆包网页登录后复制完整 Cookie 头",
			strings.Join(doubaoCoreCookies, " / "))
	}
	return ""
}
