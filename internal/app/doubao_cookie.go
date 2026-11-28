// 豆包协议：cookie 与会话身份的工具函数（从 doubao.go 拆出）。
//
// 上游是纯 cookie 认证（不需要 a_bogus 签名），所以「cookie 串怎么解析、
// 哪些项缺了算不可用」直接决定请求能不能发出去。
package app

import "strings"

// doubaoCoreCookies 缺一即判「会话不可用」的 4 个 cookie
//
// 其余辅助项（sid_guard/ttwid/odin_tt/passport_csrf_token/s_v_web_id）
// 缺失不阻断：它们属于反爬与过期类，被拦截掉不影响会话本身可用。
var doubaoCoreCookies = []string{"sessionid", "sessionid_ss", "sid_tt", "uid_tt"}

// doubaoClientParams 固化身份参数（网页指纹缺失时的兜底）
//
// 这些是桌面端网页请求的真实取值。凭据里带了 query 指纹时以指纹为准
// （见 DoubaoParseCredential），这里只保证「没有指纹也能发出去」。
var doubaoClientParams = map[string]string{
	"aid":                    "582478",
	"real_aid":               "582478",
	"version_code":           "20800",
	"pc_version":             "2.31.4",
	"device_id":              "2697515174213273",
	"tea_uuid":               "2697515174213273",
	"web_id":                 "7677868049198630415",
	"fp":                     "verify_2697515174213273",
	"chromium_version":       "147.0.7727.149",
	"runtime_version":        "3.39.0",
	"channel":                "win",
	"language":               "zh",
	"region":                 "CN",
	"sys_region":             "CN",
	"tz_name":                "Asia/Shanghai",
	"pkg_type":               "release_version",
	"client_platform":        "pc_client",
	"device_platform":        "web",
	"doubao_device_platform": "desktop",
	"web_platform":           "desktop",
	"samantha_web":           "1",
	"use-olympus-account":    "1",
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
