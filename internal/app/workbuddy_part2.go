// 本文件由 workbuddy.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// relayDeviceSalt 读取本机设备盐；不存在时生成一次并落盘
//
// 读不到/写不了时返回空串 —— 调用方据此整组不发设备头，
// 绝不现场造临时盐（每次请求都换设备号比不发更容易被判定异常）。
//
// 优先级：环境变量指定的外挂盐 > runtime/relay-device.json（不存在则生成）。
// 外挂盐只读不写：那是别家的文件，写它等于越权改别人的凭据来源。
func (a *App) relayDeviceSalt() string {
	deviceSaltOnce.Do(func() {
		read := func(p string) string {
			raw, err := os.ReadFile(p)
			if err != nil {
				return ""
			}
			var doc struct {
				Salt string `json:"salt"`
			}
			if json.Unmarshal(raw, &doc) != nil {
				return ""
			}
			if matched, _ := regexp.MatchString(`^[0-9a-f]{64}$`, doc.Salt); matched {
				return doc.Salt
			}
			return ""
		}

		if ext := relayDeviceExternalPath(); ext != "" {
			if salt := read(ext); salt != "" {
				deviceSaltVal = salt
				return
			}
		}

		path := a.relayDevicePath()
		salt := read(path)
		if salt == "" {
			// 并发首启：抢不到锁的一方等对方写完再读
			dir := filepath.Dir(path)
			if err := os.MkdirAll(dir, 0755); err == nil {
				lockPath := path + ".lock"
				lock, lerr := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0600)
				if lerr == nil {
					defer lock.Close()
					// 简化：先双检再写。flock 在 Go 里需 syscall，这里用「写入前再读一次」降低竞态概率；
					// 单实例部署下并发首启本就罕见，且盐一旦写定就不再变，最坏是多写一次同值文件。
					if s2 := read(path); s2 != "" {
						salt = s2
					} else {
						b := make([]byte, 32)
						if _, rerr := rand.Read(b); rerr == nil {
							salt = hex.EncodeToString(b)
							doc := fmt.Sprintf(`{"version":1,"salt":"%s","createdAt":"%s"}`+"\n",
								salt, time.Now().Format(time.RFC3339))
							os.WriteFile(path, []byte(doc), 0600)
						}
					}
				}
			}
		}
		deviceSaltVal = salt
	})
	return deviceSaltVal
}

// relayDeviceDigest 按 账号 + 用途 派生十六进制摘要（同一账号同一用途恒定）
func (a *App) relayDeviceDigest(purpose, accountKey string) string {
	accountKey = strings.TrimSpace(accountKey)
	salt := a.relayDeviceSalt()
	if accountKey == "" || salt == "" {
		return ""
	}
	return sha256Hex(relayDeviceNamespaceValue() + "\x00" + salt + "\x00" + purpose + "\x00" + accountKey)
}

// relayDeviceNamespaceValue 实际使用的派生命名空间
//
// 默认是本项目的常量；环境变量可覆盖成插件的命名空间，以便两边算出同一组设备号
// （需同时指向同一份盐，见 workbuddyDeviceSaltFileEnv）。
// 用 sync.Once 缓存：本函数在每次上游请求的摘要计算里被调用。
func relayDeviceNamespaceValue() string {
	deviceNamespaceOnce.Do(func() {
		if v := strings.TrimSpace(os.Getenv(workbuddyDeviceNamespaceEnv)); v != "" {
			deviceNamespaceVal = v
			return
		}
		deviceNamespaceVal = relayDeviceNamespace
	})
	return deviceNamespaceVal
}

// relayDeviceWorkBuddy WorkBuddy 设备头：36 位小写十六进制
//
// 两种来源（后者优先）：
//  1. 默认：本机盐 + 账号 uid 派生 → 同一账号稳定，不同账号不同（自动隔离）
//  2. 覆盖：relay_account_state 里为该账号存了 device_machine/device_session
//     （后台「更换设备」按钮写入）→ 直接用存的值
//
// 之所以要覆盖档：上游把设备号当风控维度，用户被标记时需要换一组干净的设备号，
// 而本机盐是全局的、改了会影响所有账号。按账号覆盖才是对的粒度。
func (a *App) relayDeviceWorkBuddy(accountKey string) (machine, session string) {
	if ov := a.relayDeviceOverride(accountKey); ov != nil {
		return ov[0], ov[1]
	}
	m := a.relayDeviceDigest("machine", accountKey)
	s := a.relayDeviceDigest("session", accountKey)
	if m == "" || s == "" {
		return "", ""
	}
	return m[:36], s[:36]
}

func sha256Hex(s string) string {
	sum := sha256Sum([]byte(s))
	return hex.EncodeToString(sum)
}

// ---------------------------------------------------------------- 请求组装

// workbuddyAcceptLanguage 语言头：国际版 en-US、国区 zh-CN
//
// 与插件 dsh-connect-workbuddy 的 acceptLanguageOf() 同规则。缺这个头不会直接被拒，
// 但它与 UA、Origin 同属"这条请求从哪来"的自述，缺一项就多一项可被静态规则挑出的差异。
func workbuddyAcceptLanguage(domain string) string {
	if WorkBuddyRegion(domain) == "global" {
		return "en-US"
	}
	return "zh-CN"
}

// workbuddyAttributionHeaders 归属头：这台客户端"是谁"，一次说清
//
// Name / Type / Product 三者**同值**（插件 balanced 档与官方客户端的做法）。
// 版本号取同一个常量，不写字面量——两个独立字面量正是版本升级时开始互相矛盾的方式。
func workbuddyAttributionHeaders(ideVersion string) []HeaderKV {
	out := []HeaderKV{
		{"X-Product", workbuddyAttributionName},
		{"X-IDE-Type", workbuddyAttributionName},
		{"X-IDE-Name", workbuddyAttributionName},
		{"X-Private-Data", "true"},
	}
	if ideVersion != "" {
		out = append(out, HeaderKV{"X-IDE-Version", ideVersion})
	}
	return out
}
