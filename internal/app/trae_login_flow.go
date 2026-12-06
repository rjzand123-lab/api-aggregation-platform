// Trae 扫码登录：发起登录、取中间态、回调地址推导。
//
// 从 trae_login.go 拆出。这里是一次登录握手的「前半段」——把 PKCE、
// 设备身份、区域端点组装成授权链接，并把中间态写进 Redis 等回调。
//
// 回调地址（traeLoginCallbackURL）也放这里：它只被发起流程使用，且其
// 语义（Trae 只接受 127.0.0.1 回调）是发起参数的一部分。

package app

import (
	"encoding/json"
	"strings"
)

// TraeIDEVersion 客户端版本号（用户真实使用的 Trae 版本）
//
// 为什么做成配置项而不是硬编码：上游可能校验版本下限，而客户端会持续升级。
// 写死一个版本号，升级后就必然失效；做成设置项只需管理员改个数字。
//
// 默认值仍是空串——宁可让上游明确报「版本不合法」，也不要编一个假版本
// 假装自己是客户端（那只会让排查时更难判断真实原因）。
func (a *App) TraeIDEVersion() string {
	return strings.TrimSpace(a.SettingGet("trae_ide_version", ""))
}

// TraeLoginStart 发起扫码登录，返回授权链接
//
// publicBase 是 HTTP 层按请求推导的候选地址（可能为空或内网），
// 回调地址固定为本机回环（见 traeLoginCallbackURL 注释）。
//
// 为什么把优先级放在这里而不是 HTTP 层：配置（settings.site_url）是管理员
// 的明确意图，必须压过任何请求头推导。放在 HTTP 层时，只要调用方直接传
// publicBase 就会绕过配置——实测踩过：内网 IP 被当成回调地址。
//
// 返回 (data, errMsg)；data 含 state / authUrl / ttl。
// 中间态（PKCE verifier + 私钥 + 设备信息）写 Redis，等回调时取用。
//
// region 决定授权页、换 token 端点与写入凭据的网关（见 traeLoginEndpoints）。
// 传空串按 CN 处理，保持既有调用方行为不变。
func (a *App) TraeLoginStart(sourceID int, publicBase string, region traeLoginRegion) (map[string]any, string) {
	if region == "" {
		region = traeLoginRegionCN
	}
	ep := traeLoginEndpointOf(region)
	privPEM, pubPEM, err := traeNewKeyPair()
	if err != nil {
		return nil, "生成设备密钥失败：" + err.Error()
	}
	verifier, challenge := traePKCE()
	state := randomHex36()
	deviceID := traeDeviceDigits()
	machineID := traeMachineID()

	ideVer := a.TraeIDEVersion()
	devInfo := traeBuildDeviceInfo(deviceID, machineID, pubPEM, ideVer)

	// 回调地址：走本站普通接口（不起临时端口，见文件头注释）
	callback := a.traeLoginCallbackURL()
	if callback == "" {
		return nil, "无法确定本站公网地址：请用公网域名访问后台，或在系统设置里填写「站点地址」" +
			"（当前通过内网 IP 访问时，Trae 授权页打不开该回调地址）"
	}

	// 参数逐字对齐客户端 buildLoginUrl（缺一个都可能被授权页判定为非法）：
	//   login_version / auth_from / login_channel / plugin_version / auth_type
	//   client_id / redirect / login_trace_id / auth_callback_url
	//   machine_id / device_id / 一组 x_* / code_challenge(+method)
	//   loginScope / doubao_passport
	osInfo := traeOSInfo()
	q := []string{
		"login_version=1",
		"auth_from=trae",
		"login_channel=native_ide",
		// plugin_version 官方取 tronBuildVersion（product.json 里是 2.3.106768），
		// 不是 "local"（"local" 只在源码/dev 环境出现）
		"plugin_version=" + traePluginVersion(a),
		"auth_type=local",
		"client_id=" + traeLoginClientID,
		"redirect=0",
		"login_trace_id=" + state,
		"auth_callback_url=" + urlQueryEscape(callback),
		"machine_id=" + machineID,
		"device_id=" + deviceID,
		// x_* 是客户端 querystring.stringify 的一组设备上下文
		"x_device_id=" + deviceID,
		"x_machine_id=" + machineID,
		"x_device_brand=",
		"x_device_type=" + osInfo,
		"x_os_version=",
		"x_app_version=" + ideVer,
		"x_app_type=stable",
		"code_challenge=" + challenge,
		"code_challenge_method=S256",
		"loginScope=toc",
		"doubao_passport=1",
	}
	authURL := ep.AuthHost + "/authorization?" + strings.Join(q, "&")

	st := traeLoginState{
		State:         state,
		CodeVerifier:  verifier,
		PrivateKeyPEM: privPEM,
		DeviceID:      deviceID,
		MachineID:     machineID,
		DeviceInfo:    devInfo,
		IDEVersion:    ideVer,
		SourceID:      sourceID,
		Region:        region,
	}
	raw, _ := json.Marshal(st)
	if err := a.Redis.SetEX(traeLoginKey(state), traeLoginTTL, string(raw)); err != nil {
		return nil, "保存登录会话失败（Redis 不可用）"
	}
	return map[string]any{
		"state":   state,
		"authUrl": authURL,
		"ttl":     traeLoginTTL,
	}, ""
}

// traeLoginGetState 取登录中间态（不存在/过期返回 nil）
func (a *App) traeLoginGetState(state string) *traeLoginState {
	if strings.TrimSpace(state) == "" {
		return nil
	}
	raw, err := a.Redis.Get(traeLoginKey(state))
	if err != nil || raw == "" {
		return nil
	}
	var st traeLoginState
	if json.Unmarshal([]byte(raw), &st) != nil {
		return nil
	}
	return &st
}

// traeLoginCallbackURL 授权回调地址（**本机回环**，不是本站地址）
//
// Trae 授权页只接受 http://127.0.0.1:<port>/authorize，理由有三（均为客户端
// 源码里的硬事实）：
//  1. 客户端 buildLoginUrl 里回调地址是写死的 `http://127.0.0.1:${i}/authorize`
//  2. 配套的本地 HTTP 服务只 `listen(0, "127.0.0.1")`，公网连不进来
//  3. i18n 文案明确写着 "回调地址不合法，仅允许本地地址"
//
// 所以服务器部署**不能**把本站地址当回调——那必然被授权页拒绝，表现为
// 「网络错误，请刷新页面重试」。
//
// 这里填的 127.0.0.1 不需要真的有人监听：Trae 只校验这个地址「合法」，
// 授权完成后浏览器跳到它、连不上就报错——但**地址栏里那条 URL 带着
// 全部授权数据**，用户把它粘回后台即可（见 TraeLoginCallbackFromURL）。
// 这就是「纯项目内、不跑任何本地脚本」的完整方案。
//
// 端口可配置（settings.trae_bridge_port，默认 34567）：纯粹为了让粘贴
// 回来的 URL 形状固定，随便一个端口都行。
func (a *App) traeLoginCallbackURL() string {
	port := a.SettingInt("trae_bridge_port", 34567)
	if port < 1024 || port > 65535 {
		port = 34567
	}
	return "http://127.0.0.1:" + itoa(port) + "/authorize"
}

// urlQueryEscape URL 查询参数转义（避免引入额外依赖时的最小实现）
func urlQueryEscape(s string) string {
	// 回调地址里只有 : / ? = & 这些字符，逐个转义即可
	r := strings.NewReplacer(
		"%", "%25", " ", "%20", ":", "%3A", "/", "%2F",
		"?", "%3F", "=", "%3D", "&", "%26", "#", "%23",
	)
	return r.Replace(s)
}
