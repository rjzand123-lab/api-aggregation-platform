// Trae 签到接口（状态查询 + 当日领取）——对应 PHP common/trae-account.php。
package app

import (
	"encoding/json"
	"net/http"
	"time"
)

// TraeCheckinStatus 查询签到状态（对齐 PHP trae_checkin_status）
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
	key := ""
	if len(accountKey) > 0 {
		key = accountKey[0]
	}
	res := a.probeHTTPForAccount(http.MethodPost, base+"/trae/api/v2/ug/checkin_credits/status",
		a.traeCheckinHeadersFor(cred, token, a.traeDeviceID(cred, accountKey...), accountKey...), body, 20*time.Second, key)
	if res.Err != nil {
		return nil, errString("签到状态查询失败：" + res.Err.Error())
	}
	var j map[string]any
	json.Unmarshal(res.Body, &j)
	code := intOf(j, "code")
	if code != 0 {
		msg := strOf(j, "message")
		if msg == "" {
			msg = "业务码 " + Itoa(code)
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
