// Trae 账号接口（签到状态、签到领取）——对应 PHP common/trae-account.php。
//
// Trae 账号走**独立的账号网关**（api.trae.cn），与推理网关
// （trae-api-cn.mchost.guru）是两个平面，用不同的端点。
package app

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// TraeAccountBase 账号网关基址（对齐 PHP trae_account_base）
func TraeAccountBase(cred map[string]any) string {
	base := strings.TrimSpace(strOf(cred, "accountBase"))
	base = strings.TrimRight(base, "/")
	if base == "" {
		base = "https://api.trae.cn"
	}
	return base
}

// TraeGatewayAllowed 账号网关域名白名单（对齐 PHP trae_gateway_allowed）
//
// 安全策略：拒绝非官方域名的凭据，防止凭据被重定向到攻击者服务器。
// 复用 TraeChatEndpoint 的同一份白名单（traeAllowedGateways），
// 保证 CN / 国际版两个区域都能用，又不会放过第三方域名。
func TraeGatewayAllowed(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	return traeHostAllowed(u.Hostname())
}

// TraeNum 数值归一（对齐 PHP trae_num）
//
// 只接受有限且非负的数值；字符串数字也接受；非法返回 nil。
func TraeNum(v any) *float64 {
	f, ok := toFloat(v)
	if !ok || f != f || f < 0 { // NaN 检查
		return nil
	}
	return &f
}

// TraeCheckinStatus 查询签到状态（对齐 PHP trae_checkin_status）
//
// 上游对失效 token 可能回 HTTP 200 + 业务码（如 1001），
// 若不拦会把「鉴权失败」误显示成「签到未开放」。
//
// 设备号必须用聊天路径那个 16 位号：上游的 checked_in / did_checked_in
// 是按它回答的，换一个陌生号会被当成没签过（实测见 trae_checkin_device.go）。
func (a *App) TraeCheckinStatus(cred map[string]any, accountKey ...string) (map[string]any, error) {
	base := TraeAccountBase(cred)
	if !TraeGatewayAllowed(base) {
		return nil, errString("Trae 凭据里的账号网关不是官方域名，已拒绝（安全策略）")
	}
	token := strOf(cred, "token")
	// req_source：CN=1 / SOLO=2
	reqSource := 1
	if strOf(cred, "product") == "solo" {
		reqSource = 2
	}
	if rs := intOf(cred, "reqSource"); rs > 0 {
		reqSource = rs
	}
	body, _ := json.Marshal(map[string]any{"req_source": reqSource})
	res := a.probeHTTP(http.MethodPost, base+"/trae/api/v2/ug/checkin_credits/status",
		traeCheckinHeaders(token, a.traeDeviceID(cred, accountKey...)), body, 20*time.Second)
	if res.Err != nil {
		return nil, errString("签到状态查询失败：" + res.Err.Error())
	}
	var j map[string]any
	json.Unmarshal(res.Body, &j)
	code := intOf(j, "code")
	if code != 0 {
		msg := strOf(j, "message")
		if msg == "" {
			msg = "业务码 " + itoa(code)
		}
		return nil, errString("签到状态查询失败：" + msg + "（token 可能已过期，请重新上传凭据）")
	}
	return map[string]any{
		"enable":       boolOf(j, "enable"),
		"checkedIn":    boolOf(j, "checked_in"),
		"didCheckedIn": boolOf(j, "did_checked_in"),
		"credits":      TraeNum(j["credits"]),
		"extraCredits": TraeNum(j["extra_credits"]),
		"code":         code,
	}, nil
}

// TraeClaimCheckin 领取当日签到（对齐 PHP trae_claim_checkin）
//
// 先读状态区分「刚领到」与「今天已领过」——claim 接口只回 code/message，
// 不读状态无法判断。
//
// 9074 的处理是**换一个全新的 16 位数字设备号**再试，而不是原地等。
// 依据（2026-11-27 实测，见 trae_checkin_device.go 文件头）：
//
//	同一账号，全新号 A/B/C → 三次全部 code:0 success
//	同一账号，再用号 A      → 9074「当前参与用户太多」
//
// 即 9074 的真实含义是「这个设备号今天已经用过」。上游把名额挂在设备号上，
// 一个号一天只能签一次，所以老账号（号当天已用掉）会永远 9074，
// 而新账号（号没用过）一次就成功——这正是「新账号能签、老账号签不了」的原因。
//
// 换出的新号会写回该账号的设备覆盖档，保持「一个账号一个设备号」的稳定关系，
// 下次签到直接用新号，不必再撞一次 9074。
func (a *App) TraeClaimCheckin(cred map[string]any) (status, msg string, checkin map[string]any) {
	return a.TraeClaimCheckinKeyed(cred, "")
}

// TraeClaimCheckinKeyed 同 TraeClaimCheckin，但带上 account_key
//
// accountKey 用于把签到换出来的新设备号写回该账号的覆盖档。传空则跳过写回
// （签到本身照常进行，只是下次会再撞一轮 9074）。
//
// 为什么不让本函数自己从 cred 推导 account_key：RelayAccountKey 需要**明文
// 凭据**，而这里只有解析后的 map；调用方（cron / 后台路由）手里都有
// acc.AccountKey，透传比反推可靠。
func (a *App) TraeClaimCheckinKeyed(cred map[string]any, accountKey string) (status, msg string, checkin map[string]any) {
	// 1) 设备号必须存在且形状合法（缺了/形状不对上游回 9004，连资格都没有）
	deviceID := a.traeDeviceID(cred, accountKey)
	if deviceID == "" {
		return "failed", "凭据里没有设备号，签到会被上游拒绝（9004）；请重新上传桌面端 storage.json", nil
	}
	if !traeCheckinDeviceValid(deviceID) {
		// 历史数据里可能存着非 16 位纯数字的号（如 32 位十六进制派生值）。
		// 与其发出去拿 9004，不如就地换一个合法的号。
		deviceID = traeNewCheckinDevice()
	}
	// 2) 读状态（失败不阻断领取）
	var before map[string]any
	if st, err := a.TraeCheckinStatus(cred, accountKey); err == nil {
		before = st
	}
	if before != nil && before["enable"] == false {
		return "disabled", "Trae 当前未开放签到", nil
	}
	if before != nil && before["checkedIn"] == true {
		return "already-claimed", "今天已签到", before
	}
	// 3) 领取（遇到「号已用过」就换新号重试）
	base := TraeAccountBase(cred)
	if !TraeGatewayAllowed(base) {
		return "failed", "Trae 凭据里的账号网关不是官方域名，已拒绝（安全策略）", nil
	}
	token := strOf(cred, "token")
	reqSource := 1
	if strOf(cred, "product") == "solo" {
		reqSource = 2
	}
	if rs := intOf(cred, "reqSource"); rs > 0 {
		reqSource = rs
	}
	body, _ := json.Marshal(map[string]any{"req_source": reqSource})

	var code int
	var lastMsg string
	rotated := "" // 换号后实际成功的号，用于回写覆盖档
	total := traeCheckinBusyRetries + 1
	for attempt := 0; attempt < total; attempt++ {
		if attempt > 0 {
			// 换号后无需久等：实测换新号立刻就能成，间隔只用来避免同秒连打
			time.Sleep(traeCheckinRetryGap())
			// 关键动作：换一个全新的 16 位数字号
			deviceID = traeNewCheckinDevice()
		}
		headers := traeCheckinHeaders(token, deviceID)
		res := a.probeHTTP(http.MethodPost, base+"/trae/api/v2/ug/checkin_credits/claim",
			headers, body, 20*time.Second)
		if res.Err != nil {
			return "failed", "签到失败：" + res.Err.Error(), nil
		}
		var j map[string]any
		json.Unmarshal(res.Body, &j)
		code = intOf(j, "code")
		lastMsg = strOf(j, "message")
		if code == 0 {
			if attempt > 0 {
				rotated = deviceID
			}
			break
		}
		// 只有「号已用过」（9074/9095）才值得换号重试；
		// 1001（认证失败）/ 9004（参数错）换号也没用。
		if !traeCheckinStaleDevice(code) {
			break
		}
	}
	if code != 0 {
		if lastMsg == "" {
			lastMsg = "业务码 " + itoaCheckin(code)
		}
		lastMsg += traeCheckinCodeHint(code)
		return "failed", lastMsg, nil
	}
	// 4) 换号成功 → 把新号写回该账号的设备覆盖档
	//
	// 为什么必须落库：不写回的话，下次签到又拿旧的（当天已用过的）号去撞，
	// 每次都要先失败一次再换号，白白多打一轮上游。
	// 写回后「一个账号一个设备号」的关系保持稳定，下次直接用能用的那个号。
	if rotated != "" {
		a.traePersistCheckinDevice(accountKey, rotated)
	}
	// 5) 领取成功，刷新状态（失败不影响结论）
	if after, err := a.TraeCheckinStatus(cred, accountKey); err == nil {
		msg = "签到成功"
		if got, ok := after["credits"].(*float64); ok && got != nil {
			msg += "，本次获得 " + trimNumStr(*got) + " 积分"
		}
		return "claimed", msg, after
	}
	return "claimed", "签到成功", nil
}

// 重写 TraeCheckin：返回 PHP 语义的状态（对齐 relay_account_checkin）
//
// accountKey 用于签到换号后写回设备覆盖档；调用方拿不到时传空即可
// （签到照常，只是下次会再撞一轮 9074）。
func (a *App) TraeCheckin(c map[string]any, accountKey ...string) TraeCheckinResult {
	key := ""
	if len(accountKey) > 0 {
		key = accountKey[0]
	}
	status, msg, _ := a.TraeClaimCheckinKeyed(c, key)
	// PHP 映射：claimed→claimed, already-claimed→already, disabled→unsupported, failed→failed
	mapped := status
	switch status {
	case "claimed":
		mapped = "claimed"
	case "already-claimed":
		mapped = "already"
	case "disabled":
		mapped = "unsupported"
	default:
		mapped = "failed"
	}
	ok := mapped == "claimed" || mapped == "already" || mapped == "unsupported"
	return TraeCheckinResult{OK: ok, Status: mapped, Message: msg}
}

// errString 构造简单错误（局部用）
func errString(s string) error { return &simpleErr{s} }

type simpleErr struct{ s string }

func (e *simpleErr) Error() string { return e.s }

var _ = strings.TrimSpace
