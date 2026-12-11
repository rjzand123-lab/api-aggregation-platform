// Trae 扫码登录：浏览器回调的解析入口。
//
// 从 trae_login.go 拆出。Trae 的回调格式与常规 OAuth 不同（授权码藏在
// authCodeInfo 这个 JSON 字符串里、state 回传时字段名被改写成驼峰），
// 这些解析细节集中在此文件，与「发起 / 轮询」的时序逻辑分开。
//
// 两条入口共用同一套解析：浏览器直接回调（TraeLoginCallback）与管理员
// 粘贴地址栏 URL（TraeLoginCallbackFromURL），避免改协议时漏掉一边。

package app

import (
	"encoding/json"
	"net/url"
	"strings"
)

// TraeLoginCallback 接收浏览器回调，把 AuthCode 存进中间态
//
// 返回 (ok, 展示给用户的文案)。用户扫码后浏览器会跳到这个接口，
// 所以返回的是一段给用户看的结果（不是 JSON）。
func (a *App) TraeLoginCallback(rawQuery string) (bool, string) {
	// 官方回调格式（见客户端 oauthLocalServer.js + loginService.y）：
	//
	//   /authorize?<整段 query>
	//     └─ 先 decodeURIComponent 一次，再 qs.parse
	//        └─ authCodeInfo 是一个 **JSON 字符串**，解析后取 AuthCode
	//
	// 关键：回调里**没有**裸 code 参数。上一版直接读 q.Get("code") 是错的，
	// 这正是「授权成功但拿不到 token」的原因。
	//
	// state 的取法（2026-11-26 实测修正）：
	//
	// 请求时我们用**下划线** `login_trace_id=<state>`，但 Trae 回传时把它
	// 改写成**驼峰** `loginTraceID=<state>`——官方自己的命名不一致。上一版
	// 只读 login_trace_id，于是永远取不到 state，被误判成「会话已过期」，
	// 这是「扫码成功却提示过期」的真正原因（Redis 里中间态明明还在）。
	//
	// 三种写法都认：官方当前回 loginTraceID，历史/未来版本可能回下划线
	// 或标准 state。都不命中才算真过期。
	decoded := rawQuery
	if d, err := url.QueryUnescape(rawQuery); err == nil && d != "" {
		decoded = d
	}
	vals, err := url.ParseQuery(decoded)
	if err != nil {
		vals, _ = url.ParseQuery(rawQuery)
	}

	state := ""
	for _, k := range []string{"loginTraceID", "login_trace_id", "state"} {
		if v := strings.TrimSpace(vals.Get(k)); v != "" {
			state = v
			break
		}
	}
	st := a.traeLoginGetState(state)
	if st == nil {
		return false, "登录会话已过期或不存在，请回到后台重新发起登录"
	}
	if e := strings.TrimSpace(vals.Get("error_code")); e != "" {
		msg := strings.TrimSpace(vals.Get("error_msg"))
		if msg == "" {
			msg = "授权失败（错误码 " + e + "）"
		}
		return false, msg
	}

	// 从 authCodeInfo（JSON 字符串）里取 AuthCode
	authCode := traeAuthCodeOf(vals)
	if authCode == "" {
		// 兼容极少数直接回 code 的情形
		authCode = strings.TrimSpace(vals.Get("code"))
	}
	if authCode == "" {
		return false, "授权回调没有带回 AuthCode（authCodeInfo 缺失），请重新扫码"
	}

	// 把 AuthCode 单独存进 Redis（与 state 同 TTL），等前端轮询时再换 token。
	//
	// 为什么单独一个键而不是写回中间态：中间态里是 PKCE verifier 与私钥，
	// 覆盖写容易漏字段；分成两个键各管一件事，读的时候也不会互相干扰。
	//
	// 顺带把回调里的身份（userInfo）一起存下来（2026-12-11）：官方授权页
	// 本来就把账号昵称给了我们，此前只取授权码、其余参数全丢，于是扫码
	// 登录的账号在后台永远只显示「UID xxx」，分不清是谁。这个值比事后再
	// 调接口查询更权威（是授权页当场给的）。
	uid, name := traeCallbackUserInfo(vals)
	payload := map[string]any{"code": authCode}
	if uid != "" {
		payload["userId"] = uid
	}
	if name != "" {
		payload["username"] = name
	}
	raw, _ := json.Marshal(payload)
	a.Redis.SetEX(traeLoginKey(state)+":code", traeLoginTTL, string(raw))
	return true, "授权成功，可以回到后台页面了"
}

// traeAuthCodeOf 从回调参数里取 AuthCode
//
// authCodeInfo 是 JSON 字符串，形如 {"AuthCode":"...","..."}。
// 官方解析路径（login.js 的 f()）：
//
//	if (t.authCodeInfo) { const a = JSON.parse(t.authCodeInfo); a.AuthCode ? r = a.AuthCode : ... }
func traeAuthCodeOf(vals url.Values) string {
	info := strings.TrimSpace(vals.Get("authCodeInfo"))
	if info == "" {
		return ""
	}
	var m map[string]any
	if json.Unmarshal([]byte(info), &m) != nil {
		return ""
	}
	// 字段名大小写两种都兼容：官方读 AuthCode，个别版本可能回 authCode
	for _, k := range []string{"AuthCode", "authCode", "auth_code"} {
		if v := strings.TrimSpace(strOf(m, k)); v != "" {
			return v
		}
	}
	return ""
}

// TraeLoginCallbackFromURL 管理员粘贴回调地址后手动完成登录
//
// 存在理由（2026-11-26）：Trae 强制回调到 127.0.0.1，而本站部署在服务器上，
// 浏览器却在管理员自己的电脑上——那个 127.0.0.1 连不上任何东西。
//
// 关键观察：回调失败只是「页面打不开」，**授权数据本身是完整的**——浏览器
// 地址栏里那条 http://127.0.0.1:<port>/authorize?authCodeInfo=... 就是我们
// 要的全部内容。所以让管理员把它复制粘回来，等价于在电脑上跑中转脚本，
// 且零依赖、零安装、跨平台。
//
// 入参是管理员粘贴的完整 URL（或只有 ? 后面的 query），解析交给
// TraeLoginCallback 复用同一套逻辑——两条入口（中转/粘贴）不各写一份，
// 避免将来改协议时漏掉一边。
func (a *App) TraeLoginCallbackFromURL(input string) (bool, string) {
	s := strings.TrimSpace(input)
	if s == "" {
		return false, "请粘贴浏览器地址栏里的完整回调地址"
	}
	// 只允许粘贴「回调地址」这一种东西：防止被当成任意 URL 抓取入口。
	// 不校验 host 是否 127.0.0.1——端口可配、个别浏览器会改写，宽松些；
	// 真正决定成败的是 query 里的 state（必须命中 Redis 里的一次性会话）。
	rawQuery := s
	if i := strings.Index(s, "?"); i >= 0 {
		rawQuery = s[i+1:]
	}
	if !strings.Contains(rawQuery, "=") {
		return false, "这段内容里没有授权参数：请确认复制的是扫码授权完成后浏览器地址栏里的完整地址"
	}
	return a.TraeLoginCallback(rawQuery)
}
