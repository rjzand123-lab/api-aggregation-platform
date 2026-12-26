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

// TraeClaimCheckinKeyed 同 TraeClaimCheckin，但带上 account_key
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

	code, lastMsg, rotated, err := a.traeClaimWithRotate(cred, accountKey, base, token, deviceID, body)
	if err != nil {
		return "failed", err.Error(), nil
	}
	if code != 0 {
		if lastMsg == "" {
			lastMsg = "业务码 " + Itoa(code)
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
func (a *App) traeClaimPrecheck(cred map[string]any, accountKey string) (deviceID, verdict, msg string, checkin map[string]any) {
	deviceID = a.traeDeviceID(cred, accountKey)
	if deviceID == "" {
		return "", "failed", "凭据里没有设备号，签到会被上游拒绝（9004）；请重新上传桌面端 storage.json", nil
	}
	if !traeCheckinDeviceValid(deviceID) {
		// 历史数据里可能存着非 16 位纯数字的号（如 32 位十六进制派生值）。
		// 与其发出去拿 9004，不如就地换一个合法的号。
		deviceID = a.traeNewUniqueCheckinDevice(accountKey)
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
func (a *App) traeClaimWithRotate(cred map[string]any, accountKey, base, token, deviceID string, body []byte) (code int, lastMsg, rotated string, err error) {
	total := traeCheckinBusyRetries + 1
	for attempt := 0; attempt < total; attempt++ {
		if attempt > 0 {
			// 换号后无需久等：实测换新号立刻就能成，间隔只用来避免同秒连打
			time.Sleep(traeCheckinRetryGap())
			// 关键动作：换一个全新的 16 位数字号
			deviceID = a.traeNewUniqueCheckinDevice(accountKey)
		}
		headers := a.traeCheckinHeadersFor(cred, token, deviceID, accountKey)
		res := a.probeHTTPForAccount(http.MethodPost, base+"/trae/api/v2/ug/checkin_credits/claim",
			headers, body, 20*time.Second, accountKey)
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
