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
func (a *App) TraeCheckinStatus(cred map[string]any) (map[string]any, error) {
	base := TraeAccountBase(cred)
	if !TraeGatewayAllowed(base) {
		return nil, errString("Trae 凭据里的账号网关不是官方域名，已拒绝（安全策略）")
	}
	token := strOf(cred, "token")
	headers := []HeaderKV{
		{"Content-Type", "application/json"},
		{"Accept", "application/json"},
		{"Authorization", "Cloud-IDE-JWT " + token},
		{"X-Ide-Token", token},
	}
	if dev := a.traeDeviceID(cred); dev != "" {
		headers = append(headers, HeaderKV{"X-Device-Id", dev})
	}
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
		headers, body, 20*time.Second)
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
func (a *App) TraeClaimCheckin(cred map[string]any) (status, msg string, checkin map[string]any) {
	// 1) 设备号必须存在
	if a.traeDeviceID(cred) == "" {
		return "failed", "凭据里没有设备号，签到会被上游拒绝（9004）；请重新上传桌面端 storage.json", nil
	}
	// 2) 读状态（失败不阻断领取）
	var before map[string]any
	if st, err := a.TraeCheckinStatus(cred); err == nil {
		before = st
	}
	if before != nil && before["enable"] == false {
		return "disabled", "Trae 当前未开放签到", nil
	}
	if before != nil && before["checkedIn"] == true {
		return "already-claimed", "今天已签到", before
	}
	// 3) 领取
	base := TraeAccountBase(cred)
	if !TraeGatewayAllowed(base) {
		return "failed", "Trae 凭据里的账号网关不是官方域名，已拒绝（安全策略）", nil
	}
	token := strOf(cred, "token")
	headers := []HeaderKV{
		{"Content-Type", "application/json"},
		{"Accept", "application/json"},
		{"Authorization", "Cloud-IDE-JWT " + token},
		{"X-Ide-Token", token},
	}
	if dev := a.traeDeviceID(cred); dev != "" {
		headers = append(headers, HeaderKV{"X-Device-Id", dev})
	}
	reqSource := 1
	if strOf(cred, "product") == "solo" {
		reqSource = 2
	}
	if rs := intOf(cred, "reqSource"); rs > 0 {
		reqSource = rs
	}
	body, _ := json.Marshal(map[string]any{"req_source": reqSource})
	res := a.probeHTTP(http.MethodPost, base+"/trae/api/v2/ug/checkin_credits/claim",
		headers, body, 20*time.Second)
	if res.Err != nil {
		return "failed", "签到失败：" + res.Err.Error(), nil
	}
	var j map[string]any
	json.Unmarshal(res.Body, &j)
	code := intOf(j, "code")
	if code != 0 {
		msg := strOf(j, "message")
		if msg == "" {
			msg = "业务码 " + itoa(code)
		}
		return "failed", msg, nil
	}
	// 4) 领取成功，刷新状态（失败不影响结论）
	if after, err := a.TraeCheckinStatus(cred); err == nil {
		msg = "签到成功"
		if got, ok := after["credits"].(*float64); ok && got != nil {
			msg += "，本次获得 " + trimNumStr(*got) + " 积分"
		}
		return "claimed", msg, after
	}
	return "claimed", "签到成功", nil
}

// 重写 TraeCheckin：返回 PHP 语义的状态（对齐 relay_account_checkin）
func (a *App) TraeCheckin(c map[string]any) TraeCheckinResult {
	status, msg, _ := a.TraeClaimCheckin(c)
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
