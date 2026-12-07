// Trae 签到接口（状态查询 + 当日领取）——对应 PHP common/trae-account.php。
//
// 签到走**独立的账号网关**（api.trae.cn），与推理网关
// （trae-api-cn.mchost.guru）是两个平面，用不同的端点。
//
// 本文件只放签到链路；基址/白名单/数值归一在 trae_account_util.go。
package app

import (
	"encoding/json"
	"net/http"
	"time"
)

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
