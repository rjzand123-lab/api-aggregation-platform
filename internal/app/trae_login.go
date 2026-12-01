// Trae 扫码登录（protocol=trae 专用）。
//
// 与 WorkBuddy 的 workbuddy_login.go 结构相同（发起 → 用户扫码 → 换 token），
// 但 Trae 的协议细节完全不同，来自官方客户端 bundle 的逆向：
//
//	GET  {loginHost}/authorization?...
//	     → 用户在浏览器扫码/登录 → 浏览器跳回 auth_callback_url?code=...
//	POST {apiHost}/trae/api/v3/oauth/ExchangeToken
//	     {ClientID, AuthCode, CodeVerifier, DeviceInfo, IDEVersion}
//	     → {Result: {Token, RefreshToken, ExpiredAt, ...}}
//
// 为什么需要它（2026-11-25）：Trae 的 JWT 过期后官方不提供自动续期，
// 唯一出路是回桌面端重新登录、重新导出 storage.json 再上传——每次都要
// 找文件，运维成本极高。扫码登录把这一步变成「点按钮 + 扫码」。
//
// 关键设计（决定长期可用性）：
//
//	① 设备身份由**我们**生成并持久化（device_id / machine_id / ECDSA 密钥对）。
//	   官方 refreshToken 绑定签发时的设备：实测拿现成凭据里的 deviceId 去
//	   ExchangeToken 会被拒（20403 Token device not match）。由我们发起授权
//	   意味着服务端记录的是我们这套设备，之后才能长期续期。
//
//	② 私钥必须能长期取回：存 relay_account_state（MySQL，走 KeyEncrypt），
//	   不放 Redis——Redis 重启/清理会丢，丢了该账号的续期能力就永久作废。
//
//	③ 登录中间态（PKCE verifier + 私钥）放 Redis 短 TTL：那只是一次性的
//	   握手数据，过期即弃，不值得入库。
//
// 安全：不回显 token 原文；私钥加密落库；回调 state 用随机串防串号。
//
// 关联：internal/app/trae.go（凭据结构）、trae_part4.go（设备号派生）、
// internal/httpsrv/adminrelayproviders*.go（路由）、
// static/js/source-modal-relay-trae-login.js（前端扫码弹窗）
package app

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	// traeLoginClientID 稳定版 TRAE 的固定 client_id（bundle 里 j2() 的默认值）
	//
	// 按**版本**区分而非按区域：cn 与 ai（国际版）共用这个桌面版 ClientID，
	// SOLO 包才用另一个（en1oxy7wnw8j9n）。用错会被 OAuth 客户端拒绝
	// （10101 refresh token is not matched to the client）。
	traeLoginClientID = "ono9krqynydwx5"
	// traeLoginTTL 登录中间态有效期（秒）：与官方授权页 5 分钟超时对齐，留一点余量
	traeLoginTTL = 600
	// traeLoginTimeout 单次上游请求超时
	traeLoginTimeout = 20
)

// traeLoginKey 登录中间态的 Redis 键（state 由我们生成，防串号）
func traeLoginKey(state string) string { return "trae_login:" + state }

// traeLoginState 一次登录握手的中间态
//
// 只放 Redis（短 TTL）：这是一次性数据，握手结束就没用了。
type traeLoginState struct {
	// State 随机串，作为 auth_callback_url 的查询参数回传
	State string `json:"s"`
	// CodeVerifier PKCE verifier（换 token 时要原样带回）
	CodeVerifier string `json:"v"`
	// PrivateKeyPEM 本次握手用的 ECDSA 私钥（DeviceProof 签名用）
	//
	// 只用于「刷新 token」的 DeviceProof；首次换 token 走 AuthCode，
	// 不需要签名，但设备公钥要随 DeviceInfo 一起提交。
	PrivateKeyPEM string `json:"k"`
	// DeviceID / MachineID 我们自己生成的设备标识（16 位数字，与官方形状一致）
	DeviceID  string `json:"d"`
	MachineID string `json:"m"`
	// DeviceInfo 已组装好的 DeviceInfo（换 token 时原样提交）
	DeviceInfo map[string]any `json:"i"`
	// IDEVersion 客户端版本号（发起时取一次，换 token 时必须用同一个）
	//
	// 为什么存中间态而不是换 token 时再读设置：管理员可能在两次请求之间改了
	// 设置项，那样 DeviceInfo 里的 ClientVersion 与 IDEVersion 就会不一致，
	// 服务端若做一致性校验会直接拒。
	IDEVersion string `json:"iv"`
	// SourceID 发起登录的源 id（0=新增渠道场景，此时不绑定）
	SourceID int `json:"sid"`
	// Region 本次登录的区域（cn / ai / enterprise）
	//
	// 必须存进中间态：换 token 的端点和写进凭据的网关都由它决定，而换 token
	// 发生在另一次 HTTP 请求里（轮询），拿不到发起时的参数。缺失时按 cn
	// 兜底（兼容部署前就在进行的登录）。
	Region traeLoginRegion `json:"r"`
}

// traePluginVersion 授权页要求的 plugin_version
//
// 官方取 product.json 的 tronBuildVersion（CN 版 3.4.24 对应 "2.3.106768"），
// 不是 "local"——"local" 只在源码/dev 环境出现。
//
// 做成配置项（settings.trae_plugin_version）而不是硬编码：客户端升级后
// 这个值会变，而写死会让扫码在某次客户端更新后突然失效。
func traePluginVersion(a *App) string {
	v := strings.TrimSpace(a.SettingGet("trae_plugin_version", ""))
	if v == "" {
		// 兜底用已知的 CN 稳定版值，避免空参数被授权页判非法
		v = "2.3.106768"
	}
	return v
}

// traeMachineID 生成 MachineID（64 位 hex）
//
// 官方取值：SHA256(主网卡 MAC) 的 hex 串，首次算完写进 storage.json 的
// telemetry.machineId 后不再变（见客户端 vs/base/node/id.js 的 Vx/vIe）。
// 取不到 MAC 时官方退化为随机 UUID。
//
// 我们拿不到用户机器的 MAC，也不该去拿——所以用随机字节做 SHA256，
// 得到的**形状**与官方完全一致（64 位小写 hex），且每个账号互不相同。
// 这比上一版「16 位纯数字」正确得多：上一版把 MachineID 和 DeviceID
// 混成同一个形状，与官方语义不符。
func traeMachineID() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		b = []byte(strconv.FormatInt(time.Now().UnixNano(), 10))
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// traeDeviceDigits 生成 16 位纯数字设备标识（DeviceID）
//
// 形状与官方 ahaDeviceService 产出的 deviceId 一致（纯数字、16 位）。
// 用 crypto/rand：不同账号必须不同，否则又变成「一台设备多账号」。
//
// 注意 DeviceID 与 MachineID 是**两个不同维度**（官方代码里
// getDeviceId() 与 this.g.machineId 分别取值）：
//   - DeviceID  16 位纯数字，来自 ahaDeviceService
//   - MachineID SHA256(主网卡 MAC) 的 64 位 hex，见 traeMachineID
func traeDeviceDigits() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		// 随机源不可用：退回时间戳派生，保证形状合法（极罕见路径）
		return strconv.FormatInt(time.Now().UnixNano()%1e16, 10)
	}
	out := make([]byte, 16)
	for i := 0; i < 16; i++ {
		out[i] = '0' + b[i]%10
	}
	return string(out)
}

// traeNewKeyPair 生成 P-256 密钥对（与官方 MBe() 一致）
//
// 返回 (privateKeyPEM, publicKeyPEM)。私钥 pkcs8 / 公钥 spki，均为 PEM。
func traeNewKeyPair() (privPEM, pubPEM string, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", err
	}
	derPriv, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return "", "", err
	}
	derPub, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return "", "", err
	}
	privPEM = string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: derPriv}))
	pubPEM = string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: derPub}))
	return privPEM, pubPEM, nil
}

// traePKCE 生成 PKCE verifier/challenge（S256，与官方 $Be() 一致）
func traePKCE() (verifier, challenge string) {
	b := make([]byte, 48)
	if _, err := rand.Read(b); err != nil {
		// 随机源不可用：用时间戳兜底（PKCE 只需一次性且不可预测）
		b = []byte(strconv.FormatInt(time.Now().UnixNano(), 10))
	}
	verifier = base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(verifier))
	challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	return verifier, challenge
}

// traeSignDeviceProof 生成 DeviceProof 签名（与官方 LBe() 完全一致）
//
// 待签串 = [method, path, clientID, refreshToken, timestamp, nonce].join("\n")
// 签名算法 = ECDSA-P256-SHA256，输出 base64。
//
// 逐字对齐的原因：这是服务端强校验的签名，差一个换行或字段顺序就会被拒。
func traeSignDeviceProof(privPEM, method, path, clientID, refreshToken string) (sig string, ts int64, nonce string, err error) {
	block, _ := pem.Decode([]byte(privPEM))
	if block == nil {
		return "", 0, "", errString("设备私钥格式不合法")
	}
	raw, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return "", 0, "", errString("设备私钥解析失败：" + err.Error())
	}
	key, ok := raw.(*ecdsa.PrivateKey)
	if !ok {
		return "", 0, "", errString("设备私钥不是 ECDSA 密钥")
	}
	ts = time.Now().Unix()
	nb := make([]byte, 16)
	if _, e := rand.Read(nb); e != nil {
		return "", 0, "", errString("随机数生成失败")
	}
	nonce = hex.EncodeToString(nb)
	toSign := strings.Join([]string{
		method, path, clientID, refreshToken, strconv.FormatInt(ts, 10), nonce,
	}, "\n")
	sum := sha256.Sum256([]byte(toSign))
	der, err := ecdsa.SignASN1(rand.Reader, key, sum[:])
	if err != nil {
		return "", 0, "", errString("签名失败：" + err.Error())
	}
	return base64.StdEncoding.EncodeToString(der), ts, nonce, nil
}

// traeBuildDeviceInfo 组装 DeviceInfo（与官方 i() 的字段集一致）
//
// 字段名必须逐字一致：DeviceID / MachineID / PlatformCode / DeviceType /
// DeviceName / DeviceModel / ClientVersion / DevicePublicKey / DeviceBrand /
// DeviceCPU / OSInfo / OSVersion。
//
// 取值原则（2026-11-26 修正）：**不编造**。
//
// 上一版这里写了 "DESKTOP" / "Windows" / "10.0" / "1.0.0" 这类占位值，
// 那是假的设备指纹——与真实客户端的取值格式毫无关系。伪造一个似真实假的
// 值，比自己明确留空更危险：留空是客户端在拿不到系统信息时的正常表现
// （官方代码即 `?? ""`），假值则可能触发一致性校验。
//
// 现取值来源：
//
//	· ClientVersion —— 管理员在设置里填的**真实**客户端版本（trae_ide_version）
//	· DeviceName / DeviceModel / DeviceBrand / DeviceCPU / OSInfo / OSVersion
//	  —— 留空，等服务端采集到真实值时再填（见文件末尾 TODO）
func traeBuildDeviceInfo(deviceID, machineID, pubPEM, appVersion string) map[string]any {
	return map[string]any{
		"DeviceID":     deviceID,
		"MachineID":    machineID,
		"PlatformCode": "IDE_PC", // 非 SOLO 包固定 IDE_PC（packageType=TRAE_CN）
		"DeviceType":   "PC",
		// DeviceName：官方是「用户名 + 本地化后缀」（如 "yiqi的电脑"），
		// 取不到才退到主机名。我们不知道用户机器的用户名，留空——
		// 官方在拿不到时也是空串（?? ""），留空是合法状态，不编造。
		"DeviceName":      "",
		"DeviceModel":     "",
		"ClientVersion":   appVersion,
		"DevicePublicKey": pubPEM,
		"DeviceBrand":     "",
		"DeviceCPU":       "",
		// OSInfo 官方是小写平台名："windows" / "mac" / Linux 发行版名。
		// 注意不是 "Windows"（大写），上一版写错了。
		"OSInfo": traeOSInfo(),
		// OSVersion 官方 Windows 下是 os.version()，形如
		// "Windows 11 Pro 10.0.22631"；macOS 是 "macOS <release>"。
		// 我们不知道用户实际系统，留空比编一个假版本号安全。
		"OSVersion": "",
	}
}

// traeOSInfo 上报的 OS 平台名（小写，与官方 getSystemInformation 口径一致）
//
// 官方取自 process.platform 并做映射：darwin→"mac"、win32→"windows"、
// 其它保持原值（Linux 会变成发行版名，需要读 /etc/os-release）。
//
// 我们跑在服务器上，报服务器自己的平台会与「桌面客户端」矛盾，所以默认
// 报 "windows"（绝大多数 Trae 用户是 Windows 桌面），并允许用设置项覆盖。
func traeOSInfo() string {
	return "windows"
}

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
	raw, _ := json.Marshal(map[string]any{"code": authCode})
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

// TraeLoginPoll 轮询登录结果
//
// 返回 map：status 为 waiting / ready / failed。
// ready 时附带 credential（凭据 JSON 串）与账号信息。
func (a *App) TraeLoginPoll(state string) map[string]any {
	st := a.traeLoginGetState(state)
	if st == nil {
		return map[string]any{"status": "failed", "error": "登录会话已过期，请重新发起"}
	}
	// 没收到回调 → 还在等
	raw, err := a.Redis.Get(traeLoginKey(state) + ":code")
	if err != nil || raw == "" {
		return map[string]any{"status": "waiting"}
	}
	var cb struct {
		Code string `json:"code"`
	}
	if json.Unmarshal([]byte(raw), &cb) != nil || cb.Code == "" {
		return map[string]any{"status": "waiting"}
	}

	// 有 code 了：换 token
	res, errMsg := a.traeExchangeAuthCode(st, cb.Code)
	if errMsg != "" {
		return map[string]any{"status": "failed", "error": errMsg}
	}
	// 一次性：换完立刻清掉 code，避免重复兑换（AuthCode 是一次性的）
	a.Redis.Del(traeLoginKey(state) + ":code")
	return res
}

// traeExchangeAuthCode 用 AuthCode 换 token 并组装凭据
//
// 返回 map（status=ready + credential + username/userId）或错误文案。
func (a *App) traeExchangeAuthCode(st *traeLoginState, authCode string) (map[string]any, string) {
	// 端点按本次登录的区域取：CN/国际版是新版路径，企业版是旧版路径
	ep := traeLoginEndpointOf(st.Region)
	path := ep.ExchangePath
	body := map[string]any{
		"ClientID":     traeLoginClientID,
		"AuthCode":     authCode,
		"CodeVerifier": st.CodeVerifier,
		"DeviceInfo":   st.DeviceInfo,
		"IDEVersion":   st.IDEVersion,
	}
	raw, _ := json.Marshal(body)
	// 请求头必须与官方 this.l("") 一致：
	//   l(t) { return { "Content-Type": "application/json", "x-cloudide-token": t } }
	// AuthCode 流程传空串。少这个头会被上游当成非法客户端。
	headers := []HeaderKV{
		{"Content-Type", "application/json"},
		{"x-cloudide-token", ""},
	}
	res := a.probeHTTP("POST", ep.ExchangeBase+path, headers, raw, traeLoginTimeout*time.Second)
	if res.Err != nil {
		return nil, "换 token 请求失败：" + res.Err.Error()
	}
	var j map[string]any
	if json.Unmarshal(res.Body, &j) != nil {
		return nil, "换 token 响应不是 JSON（HTTP " + itoa(res.HTTP) + "）"
	}
	// 业务错误（如 20403 设备不匹配）
	if e, ok := j["ResponseMetadata"].(map[string]any); ok {
		if em, ok := e["Error"].(map[string]any); ok {
			if code := strOf(em, "Code"); code != "" {
				msg := strOf(em, "Message")
				return nil, "换 token 被上游拒绝（" + code + " " + msg + "）"
			}
		}
	}
	result, _ := j["Result"].(map[string]any)
	if result == nil {
		return nil, "换 token 响应缺少 Result（HTTP " + itoa(res.HTTP) + "）"
	}
	token := strOf(result, "Token")
	refresh := strOf(result, "RefreshToken")
	if token == "" {
		return nil, "上游未返回 Token"
	}

	// 组装凭据（形状与手动上传 storage.json 解析出来的一致，复用现有转发逻辑）
	//
	// gateway / accountBase 按本次登录的区域取：写错区域会让凭据虽然能换到
	// token，却在后续推理/积分请求时打到错误集群（表现为 401 或全 404）。
	cred := map[string]any{
		"formatVersion": 2,
		"product":       "trae",
		"gateway":       ep.Gateway,
		"accountBase":   ep.AccountBase,
		"appId":         traeAppIDFor(a, nil),
		// 必须给真实版本号，不能留 0：倍率查询（trae_rates.go）与模型探测
		// （trae_probe.go）把 appVersionCode 直接塞进 X-Ide-Version-Code 头，
		// 上游要求该头是数字版本号，0 会被判非法客户端。推理链路
		// （trae_part4.go）另有兜底值，但这两条链路没有，取默认凭据表的同款值。
		"appVersionCode": traeDefaultVersionCode,
		// function 取 traeDefaultFunction（= chat_v3），不能写 "default"
		//
		// 两次修正叠加在这里：
		//   ① 2026-11-26：此处曾写死 "default"，而它不是合法槽位，导致
		//      **扫码登录得到的账号一律不可用**（上游回 no function config
		//      found），表现为「有的账号能用、有的不能用」。
		//   ② 2026-11-27：改用 chat_v3 而非 solo_agent。实测 solo_agent
		//      几乎必被 4011 限流（Solo 配额池），chat_v3 正常且不丢 tool_calls。
		//      详见 traevault_part2.go 的 traeDefaultFunction 注释。
		//
		// 口径与其它三处保持一致（都取 traeDefaultFunction）：
		//   trae_part4.go   请求构造时 function 为空的兜底
		//   trae_probe.go   目录探测的兜底
		//   traevault_part2.go 默认凭据表
		"function":     traeDefaultFunction,
		"token":        token,
		"refreshToken": refresh,
		"deviceId":     st.DeviceID,
		// 换 token 接口不返回 userId，必须从 JWT 的 data.id 里取。
		// 拿不到 userId 会让上游认不出账号 → 模型目录里看不到 deepseek-v4-flash
		// → 请求被兜底到 solo_agent 槽位 → 由 gemini-2.5-flash 应答（明显变呆）。
		// 详见 trae.go 的 TraeUserIDFromToken。
		"userId":     firstNonEmpty(strOf(result, "UserID"), TraeUserIDFromToken(token)),
		"exportedAt": a.Now().Format("2006-01-02 15:04:05"),
		// 记录我们自己的设备身份：后续自动续期必须用同一套
		"deviceMachine": st.MachineID,
		"devicePrivate": st.PrivateKeyPEM,
	}
	if exp := int64(floatOf(result, "ExpiredAt")); exp > 0 {
		cred["expiresAtMs"] = exp * 1000
	}
	if u := strOf(result, "UserName"); u != "" {
		cred["username"] = u
	}
	out, _ := json.Marshal(cred)
	return map[string]any{
		"status":     "ready",
		"credential": string(out),
		// 上游 Result 里的字段是大驼峰 UserID / UserName（与上面写进凭据的
		// "userId" 同源）。这里曾误写成小驼峰 "userId"/"userName"，而 strOf
		// 是大小写敏感的精确取值，于是扫码登录返回的 userId 恒为空——
		// 前端因此拿不到 UID（无法按账号去重），设备号派生也退化成兜底值。
		"userId":   strOf(result, "UserID"),
		"username": strOf(result, "UserName"),
	}, ""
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

// urlQueryEscape URL 查询参数转义（避免引入额外依赖时的最小实现）
func urlQueryEscape(s string) string {
	// 回调地址里只有 : / ? = & 这些字符，逐个转义即可
	r := strings.NewReplacer(
		"%", "%25", " ", "%20", ":", "%3A", "/", "%2F",
		"?", "%3F", "=", "%3D", "&", "%26", "#", "%23",
	)
	return r.Replace(s)
}
