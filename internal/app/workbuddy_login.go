// WorkBuddy 扫码/手机号登录（protocol=workbuddy 专用）。
//
// 对齐 PHP common/workbuddy-login.php：
//  1. POST {base}/v2/plugin/auth/state?platform=CLI   → {state, authUrl}
//  2. 用户在浏览器打开 authUrl 扫码/短信登录
//  3. GET {base}/v2/plugin/auth/token?state=…          → {accessToken, refreshToken, expiresIn, domain}
//  4. GET {base}/v2/plugin/login/account?state=…       → {uid, nickname, enterpriseId}
//
// 设计取舍（与 PHP 一致）：**无状态**。state 由前端持有，每次轮询原样带回，
// 服务端不落库、不占 Redis。服务端只负责转发并整理成凭据 JSON。
//
// 关键实测事实：未授权时上游回 HTTP 200 + {code:11217,msg:"login ing..."}，
// 不存在的 state 返回完全相同的响应，因此无法从上游判断「授权码是否过期」，
// 过期由前端倒计时控制（WORKBUDDY_LOGIN_STATE_TTL = 900）。
//
// 关联：internal/app/workbuddy.go（凭据结构与区域判定）、internal/httpsrv/adminrelayproviders.go（路由）
package app

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// 登录相关常量（对齐 PHP common/workbuddy-login.php）
const (
	workbuddyLoginTimeout = 20  // 秒
	workbuddyLoginTTL     = 900 // 授权码有效期（秒），前端倒计时用
	workbuddyLoginVersion = "5.7.6"
)

// workbuddyLoginBase 登录基址（按 region，与 chat 基址不同）
func workbuddyLoginBase(region string) string {
	if region == "global" {
		return "https://www.workbuddy.ai"
	}
	return "https://copilot.tencent.com"
}

// workbuddyLoginOrigin 登录用 Origin/Referer
func workbuddyLoginOrigin(region string) string {
	if region == "global" {
		return "https://www.workbuddy.ai"
	}
	return "https://www.codebuddy.cn"
}

// workbuddyLoginHeaders 登录类请求头（对齐 PHP workbuddy_login_headers）
//
// 与 chat 头部的区别：**不带** X-Agent-Intent / X-Agent-Purpose（登录不是对话），
// 也**不带** Authorization 与设备身份（未授权阶段没有 token）。
func workbuddyLoginHeaders(region string) []HeaderKV {
	origin := workbuddyLoginOrigin(region)
	return []HeaderKV{
		{"Accept", "application/json, text/plain, */*"},
		{"Content-Type", "application/json"},
		{"X-Requested-With", "XMLHttpRequest"},
		{"Origin", origin},
		{"Referer", origin + "/"},
		{"User-Agent", workbuddyClientUA},
		{"X-Product", "SaaS"},
		{"X-IDE-Type", "WorkBuddy"},
		{"X-IDE-Name", "WorkBuddy"},
		{"X-IDE-Version", workbuddyLoginVersion},
		{"X-Private-Data", "true"},
		{"x-codebuddy-request", "1"},
	}
}

// workbuddyLoginCall 发一次登录类请求并解析上游信封
//
// 对齐 PHP workbuddy_login_call：ok = HTTP 2xx 且上游 code === 0。
type workbuddyLoginReply struct {
	http int
	ok   bool
	code int
	msg  string
	data map[string]any
	err  string
}

func (a *App) workbuddyLoginCall(method, reqURL string, region string, bearer string) workbuddyLoginReply {
	headers := workbuddyLoginHeaders(region)
	if bearer != "" {
		headers = append(headers, HeaderKV{"Authorization", "Bearer " + bearer})
	}
	res := a.probeHTTP(method, reqURL, headers, []byte("{}"), workbuddyLoginTimeout*time.Second)
	if res.Err != nil {
		return workbuddyLoginReply{err: res.Err.Error()}
	}
	reply := workbuddyLoginReply{http: res.HTTP}
	var j map[string]any
	if json.Unmarshal(res.Body, &j) != nil || j == nil {
		reply.err = "响应不是 JSON"
		return reply
	}
	reply.code = intOf(j, "code")
	reply.msg = strOf(j, "msg")
	if d, ok := j["data"].(map[string]any); ok {
		reply.data = d
	}
	reply.ok = res.HTTP >= 200 && res.HTTP < 300 && reply.code == 0
	return reply
}

// WorkBuddyLoginStart 发起登录，返回授权链接
//
// 返回 (data, errMsg)；data 含 state/authUrl/ttl/region，errMsg 非空表示失败。
func (a *App) WorkBuddyLoginStart(region string) (map[string]any, string) {
	// PHP: $region = $region === 'global' ? 'global' : 'cn';
	if region != "global" {
		region = "cn"
	}
	base := workbuddyLoginBase(region)
	r := a.workbuddyLoginCall(http.MethodPost, base+"/v2/plugin/auth/state?platform=CLI", region, "")
	if !r.ok {
		msg := r.err
		if msg == "" {
			msg = "上游拒绝：" + firstNonEmpty(r.msg, "HTTP "+strconv.Itoa(r.http))
		}
		return nil, msg
	}
	state := strOf(r.data, "state")
	authURL := strOf(r.data, "authUrl")
	if state == "" || authURL == "" {
		return nil, "上游未返回 state/authUrl"
	}
	return map[string]any{
		"state":   state,
		"authUrl": authURL,
		"ttl":     workbuddyLoginTTL,
		"region":  region,
	}, ""
}

// WorkBuddyLoginPoll 轮询登录结果
//
// 返回 map：status 为 waiting / ready / failed。
func (a *App) WorkBuddyLoginPoll(state, region string) map[string]any {
	// PHP: $region = $region === 'global' ? 'global' : 'cn';
	if region != "global" {
		region = "cn"
	}
	// 上游对不存在的 state 也回同样响应，但 state 形状先做基本校验，便于尽早拒绝脏输入
	if !workbuddyStateOK(state) {
		return map[string]any{"status": "failed", "error": "state 格式不合法"}
	}
	base := workbuddyLoginBase(region)
	q := "?state=" + url.QueryEscape(state)

	// 1) 换 token
	t := a.workbuddyLoginCall(http.MethodGet, base+"/v2/plugin/auth/token"+q, region, "")
	access := strOf(t.data, "accessToken")
	if access == "" {
		// 11217 / 未授权：一律视为「还在等」。上游对不存在的 state 也给同样响应，
		// 所以这里无法区分「过期」，过期由前端倒计时负责
		return map[string]any{"status": "waiting"}
	}

	// 2) 拿账号信息（uid 决定后续权限与请求头）
	a2 := a.workbuddyLoginCall(http.MethodGet, base+"/v2/plugin/login/account"+q, region, access)
	uid := strOf(a2.data, "uid")
	if uid == "" {
		// token 有了但账号还没就绪：继续等，避免把半份凭据交给用户
		return map[string]any{"status": "waiting"}
	}

	expiresIn := intOf(t.data, "expiresIn")
	cred := &WorkBuddyCred{
		AccessToken:  access,
		RefreshToken: strOf(t.data, "refreshToken"),
		UID:          uid,
		Domain:       strOf(t.data, "domain"),
		EnterpriseID: strOf(a2.data, "enterpriseId"),
	}
	if expiresIn > 0 {
		cred.ExpiresAtMs = a.Now().UnixMilli() + int64(expiresIn)*1000
	}
	return map[string]any{
		"status":     "ready",
		"credential": cred,
		"nickname":   strOf(a2.data, "nickname"),
	}
}

// workbuddyStateOK 授权码形状校验（上游是十六进制串）
func workbuddyStateOK(state string) bool {
	s := strings.TrimSpace(state)
	if len(s) < 20 || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') && (r < 'A' || r > 'F') && r != '-' {
			return false
		}
	}
	return true
}
