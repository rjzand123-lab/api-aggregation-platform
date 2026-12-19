// Trae 账号身份补全（昵称 / userId）。
package app

import (
	"encoding/json"
	"net/url"
	"strings"
	"time"
)

// traeUserInfoPath 身份查询端点（只有旧版路径存在，新版是 404）
const traeUserInfoPath = "/cloudide/api/v3/trae/GetUserInfo"

// TraeGetUserInfo 用现有 token 查询账号身份
//
// 返回 (userId, screenName, 错误文案)。任何一步失败都返回空值 + 原因，
// 调用方按「拿不到就不显示」处理，不阻断主流程。
func (a *App) TraeGetUserInfo(cred map[string]any) (string, string, string) {
	if cred == nil {
		return "", "", "凭据为空"
	}
	token := strings.TrimSpace(strOf(cred, "token"))
	if token == "" {
		return "", "", "凭据里没有 token"
	}
	base := TraeAccountBase(cred)
	if !TraeGatewayAllowed(base) {
		return "", "", "账号网关不是官方域名，已拒绝"
	}
	body, _ := json.Marshal(map[string]any{
		"ReqSource":  "IDE",
		"IDEVersion": a.TraeIDEVersion(),
	})
	res := a.probeHTTP("POST", base+traeUserInfoPath, []HeaderKV{
		{"Content-Type", "application/json"},
		{"Accept", "application/json"},
		{"User-Agent", traeClientUA(cred)},
		{"X-Cloudide-Token", token},
	}, body, 15*time.Second)
	if res.Err != nil {
		return "", "", "查询账号信息失败：网络错误"
	}
	if res.HTTP < 200 || res.HTTP >= 300 {
		return "", "", "查询账号信息失败：HTTP " + Itoa(res.HTTP)
	}
	var j map[string]any
	if json.Unmarshal(res.Body, &j) != nil {
		return "", "", "查询账号信息失败：响应不是 JSON"
	}
	result, _ := j["Result"].(map[string]any)
	if result == nil {
		return "", "", "查询账号信息失败：响应缺少 Result"
	}
	// 字段是大驼峰 UserID / ScreenName（与登录回调的 userInfo 同源）
	return strings.TrimSpace(strOf(result, "UserID")),
		strings.TrimSpace(strOf(result, "ScreenName")), ""
}

// TraeFillIdentity 补齐凭据里缺失的 userId / username（就地修改并返回是否改动）
func (a *App) TraeFillIdentity(cred map[string]any) bool {
	if cred == nil {
		return false
	}
	needUID := strings.TrimSpace(strOf(cred, "userId")) == ""
	needName := strings.TrimSpace(strOf(cred, "username")) == ""
	if !needUID && !needName {
		return false
	}
	changed := false
	// userId 可以白嫖 JWT，不必发请求
	if needUID {
		if uid := TraeUserIDFromToken(strOf(cred, "token")); uid != "" {
			cred["userId"] = uid
			needUID = false
			changed = true
		}
	}
	if !needUID && !needName {
		return changed
	}
	uid, name, msg := a.TraeGetUserInfo(cred)
	if msg != "" {
		// 查不到就保持「JWT 补到的那部分」，不把已有改动丢掉
		return changed
	}
	if needUID && uid != "" {
		cred["userId"] = uid
		changed = true
	}
	if needName && name != "" {
		cred["username"] = name
		changed = true
	}
	return changed
}

// traeCallbackUserInfo 从扫码回调的 userInfo 参数里取身份
func traeCallbackUserInfo(vals url.Values) (string, string) {
	raw := strings.TrimSpace(vals.Get("userInfo"))
	if raw == "" {
		return "", ""
	}
	var m map[string]any
	for i := 0; i < 3; i++ {
		if json.Unmarshal([]byte(raw), &m) == nil {
			break
		}
		next, err := url.QueryUnescape(raw)
		if err != nil || next == raw {
			return "", ""
		}
		raw = next
	}
	if m == nil {
		return "", ""
	}
	return strings.TrimSpace(strOf(m, "UserID")),
		strings.TrimSpace(strOf(m, "ScreenName"))
}
