// 豆包协议：cookie 与会话身份的工具函数（从 doubao.go 拆出）。
//
// 上游是纯 cookie 认证（不需要 a_bogus 签名），所以「cookie 串怎么解析、
// 哪些项缺了算不可用」直接决定请求能不能发出去。
package app

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"
)

// doubaoCoreCookies 缺一即判「会话不可用」的 4 个 cookie；其余辅助项
// （sid_guard/ttwid/odin_tt 等反爬类）缺失不阻断会话本身可用。
var doubaoCoreCookies = []string{"sessionid", "sessionid_ss", "sid_tt", "uid_tt"}

// doubaoClientParams 固化身份参数（网页指纹缺失时的兜底）
//
// 设备级参数（device_id/tea_uuid/web_id）不写在这里：写死会让活动类接口
// 按「别人的设备」隔离（2026-12-13 实测），由 doubaoDeviceParams 按凭据现算。
var doubaoClientParams = map[string]string{
	"aid":                    "497858",
	"real_aid":               "497858",
	"version_code":           "20800",
	"pc_version":             "3.46.7",
	"doubao_pc_version":      "3.46.7",
	"language":               "zh",
	"region":                 "CN",
	"sys_region":             "CN",
	"tz_name":                "Asia/Shanghai",
	"pkg_type":               "release_version",
	"device_platform":        "web",
	"doubao_device_platform": "web",
	"web_platform":           "browser",
	"samantha_web":           "1",
	"use-olympus-account":    "1",
}

// doubaoDeviceParams 设备级参数：必须与凭据同源不能跨账号复用。
//
// 写死的 device_id 会让活动类接口全挂（2026-12-13 实测）；真实网页的
// device_id 就是 LARK JWT 的 web_device_id，按凭据现算，缺了再派生。
func doubaoDeviceParams(cred *DoubaoCredential) map[string]string {
	if cred == nil {
		return map[string]string{}
	}
	dev := doubaoDeviceID(cred)
	return map[string]string{
		"device_id": dev,
		"tea_uuid":  dev,
		"web_id":    dev,
		"fp":        "verify_" + dev,
	}
}

// doubaoDeviceID 设备号：先取 LARK JWT 的 web_device_id，再按 uid_tt 派生
func doubaoDeviceID(cred *DoubaoCredential) string {
	if cred == nil {
		return ""
	}
	if id := larkWebDeviceID(doubaoCookiePairs(cred.Cookie)["LARK_SUITE_ACCESS_TOKEN"]); id != "" {
		return id
	}
	seed := doubaoCookiePairs(cred.Cookie)["uid_tt"]
	if seed == "" {
		// 没有 uid_tt 时按整串 cookie 派生：绝不能退化到所有账号共用的固定设备号。
		sum := sha256.Sum256([]byte(cred.Cookie))
		seed = hex.EncodeToString(sum[:16])
	}
	return doubaoDerivedID(seed)
}

// larkWebDeviceID 从 LARK 访问令牌的 JWT payload 里取 web_device_id
//
// 真实网页把 device_id / tea_uuid / web_id 都填成这个值（抓包 2026-12-13）。
// JWT 是 JWS 三段式，payload 段的 base64url 解出来就是 JSON。
func larkWebDeviceID(token string) string {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var m struct {
		SessionExtra struct {
			WebDeviceID string `json:"web_device_id"`
		} `json:"session_extra"`
	}
	if err := json.Unmarshal(payload, &m); err != nil {
		return ""
	}
	return strings.TrimSpace(m.SessionExtra.WebDeviceID)
}

// doubaoDerivedID 按账号派生稳定设备号（16 位数字，与上游形态一致）
func doubaoDerivedID(seed string) string {
	if seed == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("doubao-device\x00" + seed))
	var b strings.Builder
	for i := 0; i < 16; i++ {
		b.WriteByte(byte('0' + sum[i]%10))
	}
	return b.String()
}

// doubaoCookieOK cookie 串是否含全部必需项
func doubaoCookieOK(cookie string) bool {
	if strings.TrimSpace(cookie) == "" {
		return false
	}
	pairs := doubaoCookiePairs(cookie)
	for _, name := range doubaoCoreCookies {
		if strings.TrimSpace(pairs[name]) == "" {
			return false
		}
	}
	return true
}

// doubaoCookiePairs 解析 cookie 串为键值表
//
// 同名 cookie 只保留**先出现的那个**（与浏览器 cookie 优先级一致）。
func doubaoCookiePairs(cookie string) map[string]string {
	out := make(map[string]string, 16)
	for _, part := range strings.Split(cookie, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		if _, dup := out[k]; dup {
			continue
		}
		out[k] = strings.TrimSpace(v)
	}
	return out
}

// DoubaoMaskCookie 日志脱敏：只保留 cookie 项名与前 4 位值，绝不输出完整会话
func DoubaoMaskCookie(cookie string) string {
	pairs := doubaoCookiePairs(cookie)
	if len(pairs) == 0 {
		return "(空)"
	}
	names := make([]string, 0, len(doubaoCoreCookies))
	for _, name := range doubaoCoreCookies {
		if v := pairs[name]; v != "" {
			names = append(names, name+"="+runePrefix(v, 4)+"***")
		}
	}
	if len(names) == 0 {
		return "(缺少必需 cookie)"
	}
	return strings.Join(names, " ")
}

// doubaoUUID 生成 8-4-4-4-12 形式的 UUID（web_tab_id / 消息 id 用）
func doubaoUUID() string {
	h := randomHex(32)
	if len(h) < 32 {
		return "00000000-0000-4000-8000-000000000000"
	}
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}
