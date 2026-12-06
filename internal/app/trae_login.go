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
//
// 本文件只保留「协议总览 + 常量 + 中间态类型」。拆分原因：原文件 706 行
// 超过 240 行死线，按职责拆成下面几个文件，函数体逐字搬迁未改一个字节：
//
//	trae_login.go        总览 / 常量 / traeLoginKey / traeLoginState
//	trae_device.go       设备身份的随机生成（机器号、设备号、密钥对、PKCE）
//	trae_device_info.go  DeviceInfo 组装与 DeviceProof 签名（安全相关）
//	trae_login_flow.go   发起登录、取中间态、回调地址推导
//	trae_login_callback.go 浏览器回调解析与「粘贴地址完成登录」
//	trae_login_poll.go   轮询与用 AuthCode 换 token 组凭据

package app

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
