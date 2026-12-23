// Trae 每账号设备档案：按账号稳定派生，聊天/目录/额度/倍率共用同一套参数。
//
// 设备号与机器码来自登录凭据；类型/系统/品牌/CPU 等按账号种子派生，
// 同一账号恒定、不同账号分散，保证「一套账号一套设备」。
package app

import (
	"crypto/sha256"
	"strings"
)

// traeDefaultIDEVersion 设置缺失时的客户端版本（与设置项 trae_ide_version 同口径）
const traeDefaultIDEVersion = "3.4.24"

var (
	traeBrandChoices = []string{"Lenovo", "Dell", "HP", "ASUS", "HUAWEI", "Acer", "MSI", "ThinkPad"}
	traeCPUChoices   = []string{
		"Intel(R) Core(TM) i5-12400", "Intel(R) Core(TM) i7-12700",
		"Intel(R) Core(TM) i9-13900K", "AMD Ryzen 5 5600X",
		"AMD Ryzen 7 5800X", "AMD Ryzen 9 5950X",
		"Intel(R) Core(TM) i5-10400F", "AMD Ryzen 5 3600",
	}
	traeModelChoices = []string{
		"90RK0001CD", "Latitude 5420", "ProBook 450 G8", "VivoBook 15",
		"MateBook D14", "Aspire 5 A515", "Prestige 15", "ThinkPad E14",
	}
	traeOSChoices = []string{
		"Windows 11 Pro 10.0.22631", "Windows 11 Home 10.0.22621",
		"Windows 11 Pro 10.0.22621", "Windows 10 Pro 10.0.19045",
		"Windows 10 Home 10.0.19044", "Windows 10 Pro 10.0.19043",
	}
)

// traeProfilePick 按种子稳定选一项（同账号恒定、不同账号分散）
func traeProfilePick(seed, purpose string, options []string) string {
	if len(options) == 0 {
		return ""
	}
	sum := sha256.Sum256([]byte(seed + "\x00" + purpose))
	return options[int(sum[0])%len(options)]
}

// traeProfileSeed 设备档案种子：登录机器码优先，其次账号键/设备号
func traeProfileSeed(cred map[string]any, accountKey string) string {
	if s := strings.TrimSpace(strOf(cred, "deviceMachine")); s != "" {
		return s
	}
	if s := strings.TrimSpace(accountKey); s != "" {
		return s
	}
	if s := strings.TrimSpace(strOf(cred, "userId")); s != "" {
		return s
	}
	return strings.TrimSpace(strOf(cred, "deviceId"))
}

// traeDeviceName 生成桌面主机名（DESKTOP-XXXXXX，与官方默认命名同形）
func traeDeviceName(seed string) string {
	sum := sha256.Sum256([]byte(seed + "\x00deviceName"))
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ0123456789"
	out := make([]byte, 6)
	for i := 0; i < 6; i++ {
		out[i] = alphabet[int(sum[i])%len(alphabet)]
	}
	return "DESKTOP-" + string(out)
}

// traeDeviceProfile 按种子派生完整设备描述（不含设备号/机器码）
func traeDeviceProfile(seed string) map[string]string {
	return map[string]string{
		"deviceType":  "windows",
		"deviceBrand": traeProfilePick(seed, "brand", traeBrandChoices),
		"deviceCpu":   traeProfilePick(seed, "cpu", traeCPUChoices),
		"deviceModel": traeProfilePick(seed, "model", traeModelChoices),
		"osVersion":   traeProfilePick(seed, "os", traeOSChoices),
		"deviceName":  traeDeviceName(seed),
	}
}

// traeProfileOf 取该账号的档案：凭据里已存的优先，缺失按种子派生
func traeProfileOf(cred map[string]any, seed string) map[string]string {
	out := traeDeviceProfile(seed)
	for _, k := range []string{"deviceType", "deviceBrand", "deviceCpu", "deviceModel", "osVersion", "deviceName"} {
		if v := strings.TrimSpace(strOf(cred, k)); v != "" {
			out[k] = v
		}
	}
	return out
}

// traeAppVersionOf 该账号使用的客户端版本：设置优先，其次凭据，最后默认
func (a *App) traeAppVersionOf(cred map[string]any) string {
	if v := a.TraeIDEVersion(); v != "" {
		return v
	}
	if v := strings.TrimSpace(strOf(cred, "appVersion")); v != "" {
		return v
	}
	return traeDefaultIDEVersion
}

// traeVersionCodeOf 该账号发往上游的版本号（对齐插件 normalizeTraeVersionCode）：
// 用户凭据若自带真实数字构建号则原样用；否则按地区发花名册版本号。
func traeVersionCodeOf(cred map[string]any) int {
	v := intOf(cred, "appVersionCode")
	if v > 0 && v != traeLegacyVersionCode && v != traeDefaultVersionCode {
		return v
	}
	if traeIsIntlCredential(cred) {
		return traeRosterVersionCodeSG
	}
	return traeRosterVersionCodeCN
}

// traeMachineFor 该账号聊天/刷新共用的机器码（64 位十六进制）
func traeMachineFor(cred map[string]any, seed string) string {
	if m := strings.TrimSpace(strOf(cred, "machineId")); m != "" {
		return m
	}
	if m := strings.TrimSpace(strOf(cred, "deviceMachine")); m != "" {
		return m
	}
	if seed == "" {
		return ""
	}
	return sha256Hex("trae-machine\x00" + seed)
}

// traeIdentityHeaders 该账号发往 Trae 的设备身份头（聊天/目录/额度/倍率共用）
func (a *App) traeIdentityHeaders(cred map[string]any, accountKey ...string) []HeaderKV {
	key := ""
	if len(accountKey) > 0 {
		key = strings.TrimSpace(accountKey[0])
	}
	if key == "" {
		key = strings.TrimSpace(strOf(cred, "userId"))
	}
	seed := traeProfileSeed(cred, key)
	prof := traeProfileOf(cred, seed)
	appVer := a.traeAppVersionOf(cred)
	out := make([]HeaderKV, 0, 9)
	if dev := a.traeDeviceID(cred, accountKey...); dev != "" {
		out = append(out, HeaderKV{"x-device-id", dev})
	}
	if m := traeMachineFor(cred, seed); m != "" {
		out = append(out, HeaderKV{"x-machine-id", m})
	}
	out = append(out,
		HeaderKV{"x-device-type", prof["deviceType"]},
		HeaderKV{"x-device-brand", prof["deviceBrand"]},
		HeaderKV{"x-device-cpu", prof["deviceCpu"]},
		HeaderKV{"x-os-version", prof["osVersion"]},
		HeaderKV{"x-app-version", appVer},
		HeaderKV{"x-ide-version", appVer},
	)
	return out
}

// TraeDeviceView 该账号实际发往 Trae 的设备参数（白名单，不含 token/私钥）
func (a *App) TraeDeviceView(cred map[string]any, accountKey string) map[string]any {
	key := strings.TrimSpace(accountKey)
	if key == "" {
		key = strings.TrimSpace(strOf(cred, "userId"))
	}
	seed := traeProfileSeed(cred, key)
	prof := traeProfileOf(cred, seed)
	appVer := a.traeAppVersionOf(cred)
	versionCode := Itoa(traeVersionCodeOf(cred))
	dev := a.traeDeviceID(cred, key)
	machine := traeMachineFor(cred, seed)
	loginDev := strings.TrimSpace(strOf(cred, "deviceId"))
	overridden := key != "" && a.relayDeviceOverride(key) != nil
	items := []map[string]any{}
	add := func(name, label, value, scope, note string) {
		items = append(items, map[string]any{
			"name": name, "label": label, "value": value,
			"scope": scope, "scope_text": traeScopeText(scope), "note": note,
		})
	}
	devNote := "按账号派生（默认）"
	if overridden {
		devNote = "后台单独设置（覆盖档）"
	} else if traeCheckinDeviceValid(loginDev) && loginDev == dev {
		devNote = "登录设备号"
	}
	add("x-device-id", "设备号", dev, "account", devNote)
	add("x-machine-id", "机器码", machine, "account", "登录机器码")
	add("x-device-type", "设备类型", prof["deviceType"], "account", "账号设备档案")
	add("x-device-brand", "设备品牌", prof["deviceBrand"], "account", "账号设备档案")
	add("x-device-cpu", "处理器", prof["deviceCpu"], "account", "账号设备档案")
	add("x-os-version", "系统版本", prof["osVersion"], "account", "账号设备档案")
	add("x-app-version", "客户端版本", appVer, "shared", "全站统一（设置项）")
	add("x-ide-version", "IDE 版本", appVer, "shared", "全站统一（设置项）")
	add("x-app-version-code", "构建号", versionCode, "shared", "全站统一（官方构建号）")
	add("x-ide-version-code", "IDE 构建号", versionCode, "shared", "全站统一（官方构建号）")
	add("x-app-id", "产品标识", traeAppIDFor(a, cred), "shared", "全站统一")
	add("x-ide-version-type", "版本类型", "stable", "shared", "全站统一")
	add("x-plugin-channel", "插件渠道", "icube-ai", "shared", "全站统一")
	add("request-traffic-type", "流量类型", "prod", "shared", "全站统一")
	add("User-Agent", "客户端标识", "Trae/"+versionCode, "shared", "全站统一")
	add("x-custom-trace-id", "追踪号", "每次请求随机", "shared", "每个请求重新生成")
	warnings := []string{}
	if overridden && traeCheckinDeviceValid(loginDev) && loginDev != dev {
		warnings = append(warnings, "当前使用后台单独设置的设备号；恢复默认后会改用登录设备号。")
	}
	if strings.TrimSpace(strOf(cred, "userId")) == "" {
		warnings = append(warnings, "凭据里没有账号 UID，设备号只能按登录设备号/内容指纹回退，建议重新扫码登录。")
	}
	if machine == "" {
		warnings = append(warnings, "凭据缺少机器码，无法发送 x-machine-id，请重新扫码登录。")
	}
	login := map[string]any{
		"user_id":      strings.TrimSpace(strOf(cred, "userId")),
		"username":     strings.TrimSpace(strOf(cred, "username")),
		"device_id":    loginDev,
		"machine_id":   strings.TrimSpace(strOf(cred, "deviceMachine")),
		"has_key":      strings.TrimSpace(strOf(cred, "devicePrivate")) != "",
		"device_name":  prof["deviceName"],
		"device_model": prof["deviceModel"],
	}
	return map[string]any{
		"device_id":  dev,
		"overridden": overridden,
		"items":      items,
		"login":      login,
		"warnings":   warnings,
	}
}

// traeScopeText 参数作用域的中文说明
func traeScopeText(scope string) string {
	switch scope {
	case "account":
		return "账号专属"
	case "shared":
		return "全站共用"
	}
	return "当前缺失"
}
