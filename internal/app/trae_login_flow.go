// Trae 扫码登录：发起登录、取中间态、回调地址推导。

package app

import (
	"encoding/json"
	"strings"
)

// TraeIDEVersion 客户端版本号（用户真实使用的 Trae 版本）
func (a *App) TraeIDEVersion() string {
	return strings.TrimSpace(a.SettingGet("trae_ide_version", ""))
}

// TraeLoginStart 发起扫码登录，返回授权链接
func (a *App) TraeLoginStart(sourceID int, region traeLoginRegion) (map[string]any, string) {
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
	if ideVer == "" {
		ideVer = traeDefaultIDEVersion
	}
	prof := traeDeviceProfile(machineID)
	devInfo := traeBuildDeviceInfoProfiled(deviceID, machineID, pubPEM, ideVer, prof)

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
		"x_device_brand=" + prof["deviceBrand"],
		"x_device_type=" + prof["deviceType"],
		"x_os_version=" + prof["osVersion"],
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
func (a *App) traeLoginCallbackURL() string {
	port := a.SettingInt("trae_bridge_port", 34567)
	if port < 1024 || port > 65535 {
		port = 34567
	}
	return "http://127.0.0.1:" + Itoa(port) + "/authorize"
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
