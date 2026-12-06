// 本文件承接 trae_account.go 的「签到领取」部分。
//
// 抽出来的原因：领取这段的核心不是发请求，而是「9074 是设备号当天已用掉，
// 所以换新号重试并把新号写回」——这条经验值需要独立的空间讲清楚。
package app

import (
	"encoding/json"
	"net/http"
	"time"
)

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
	// 1) 设备号 + 2) 状态预检（任一步失败都可能直接有结论，不必去打领取接口）
	deviceID, verdict, vMsg, vCheckin := a.traeClaimPrecheck(cred, accountKey)
	if verdict != "" {
		return verdict, vMsg, vCheckin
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

	code, lastMsg, rotated, err := a.traeClaimWithRotate(base, token, deviceID, body)
	if err != nil {
		return "failed", err.Error(), nil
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

// traeClaimPrecheck 准备设备号并读一次签到状态，给出「还要不要领取」的结论
//
// verdict 非空即表示已有结论（failed / disabled / already-claimed），
// 调用方应原样返回，不要再打领取接口。
//
// 设备号先判存在再判形状：缺了/形状不对上游回 9004，连资格都没有，
// 与其发出去拿错误码，不如就地换一个合法号。
func (a *App) traeClaimPrecheck(cred map[string]any, accountKey string) (deviceID, verdict, msg string, checkin map[string]any) {
	deviceID = a.traeDeviceID(cred, accountKey)
	if deviceID == "" {
		return "", "failed", "凭据里没有设备号，签到会被上游拒绝（9004）；请重新上传桌面端 storage.json", nil
	}
	if !traeCheckinDeviceValid(deviceID) {
		// 历史数据里可能存着非 16 位纯数字的号（如 32 位十六进制派生值）。
		// 与其发出去拿 9004，不如就地换一个合法的号。
		deviceID = traeNewCheckinDevice()
	}
	// 读状态（失败不阻断领取）
	var before map[string]any
	if st, err := a.TraeCheckinStatus(cred, accountKey); err == nil {
		before = st
	}
	if before != nil && before["enable"] == false {
		return deviceID, "disabled", "Trae 当前未开放签到", nil
	}
	if before != nil && before["checkedIn"] == true {
		return deviceID, "already-claimed", "今天已签到", before
	}
	return deviceID, "", "", nil
}

// traeClaimWithRotate 反复调用 claim 接口，遇到「设备号已用过」就换新号
//
// 返回值：
//   - code / lastMsg：最后一次上游回的业务码与消息（code==0 表示成功）
//   - rotated：换号后真正成功的那个号（未换号则空串）
//   - err：网络层失败，调用方需原样当作失败返回
//
// 只有 9074/9095 才换号重试；1001（认证失败）/9004（参数错）换号也没用。
func (a *App) traeClaimWithRotate(base, token, deviceID string, body []byte) (code int, lastMsg, rotated string, err error) {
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
			return 0, "", "", errString("签到失败：" + res.Err.Error())
		}
		var j map[string]any
		json.Unmarshal(res.Body, &j)
		code = intOf(j, "code")
		lastMsg = strOf(j, "message")
		if code == 0 {
			if attempt > 0 {
				rotated = deviceID
			}
			return code, lastMsg, rotated, nil
		}
		// 只有「号已用过」（9074/9095）才值得换号重试；
		// 1001（认证失败）/ 9004（参数错）换号也没用。
		if !traeCheckinStaleDevice(code) {
			break
		}
	}
	return code, lastMsg, rotated, nil
}
