// Trae 账号身份补全（昵称 / userId）。
//
// 职责：把「账号叫什么」这件事收口。凭据里只有 userId 时后台只能显示
// 「UID 1234…」，管理员根本分不清是哪个号。
//
// 两条来源，按权威性排序：
//  1. 扫码登录回调里的 `userInfo`（官方授权页直接给的，最权威）；
//  2. `GetUserInfo` 接口（拿现有 token 反问「我是谁」，适用于存量账号）。
//
// ## 实测（2026-12-11）
//
// POST {accountBase}/cloudide/api/v3/trae/GetUserInfo
//   body {"ReqSource":"IDE","IDEVersion":"<版本>"}
//   header X-Cloudide-Token: <token>
// → Result.UserID / Result.ScreenName
//
// 注意：新版路径 `/trae/api/v3/oauth/GetUserInfo` 是 404，只有旧版路径存在。
//
// 安全：本文件只读取身份字段，不打印、不返回任何 token。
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
		{"User-Agent", traeRefreshUA},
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
//
// 只在字段为空时写，已有值一律不动：上传 storage.json 得到的 username
// 是官方客户端写的，比我们从接口拿到的更权威。
//
// 为什么必须补 userId：上游靠它认账号，认不出来就拿不到该账号下的模型
// 目录，请求会被兜底到别的槽位，表现就是「Trae 明显变呆」。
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
//
// 官方回调把身份塞在 `userInfo` 这个 **JSON 字符串**里（与 authCodeInfo 同
// 一种形态）。字段是 UserID / ScreenName。
//
// ## 为什么要先解两层（2026-12-11 实测）
//
// 回调里 `userInfo` 的值经过了两层 URL 编码，只解一次会得到乱码
// （trae-cn-ref 实测过「昵称变成 Óû§8847309959」）。所以这里最多解两次，
// 解到能 JSON 解析为止。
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
