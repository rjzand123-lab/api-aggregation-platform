// Trae 签到设备号与 9074 处理（protocol=trae 专用）。
package app

import (
	"math/rand"
	"strings"
	"time"
)

const (
	// traeCheckinBusyCode 9074「当前参与用户太多」
	//
	// 实测它同时表示「这个设备号今天已经用过」，见文件头。
	traeCheckinBusyCode = 9074

	// traeCheckinDeviceAlreadyCode 9095「当前设备今日已经签到」
	//
	// 换号也救不了（号本身已经用掉），但换**新号**可以——
	// 两者区别见 traeCheckinIsStaleDevice。
	traeCheckinDeviceAlreadyCode = 9095

	// traeCheckinAuthFailedCode 1001「无法认证」
	//
	// token 失效或账号被风控，需要重新导出凭据。
	traeCheckinAuthFailedCode = 1001

	// traeCheckinParamErrorCode 9004 参数错误
	//
	// 设备号缺失或格式不对（非 16 位纯数字）时上游回这个。
	traeCheckinParamErrorCode = 9004

	// traeCheckinBusyRetries 遇到 9074 时的换号重试次数
	//
	// 每次换一个全新号，实测每次换号都能成功，所以 2 次足够。
	// 保留余量而不是无限重试：换号成功率高，不需要把上游打爆。
	traeCheckinBusyRetries = 2

	// traeCheckinBusyRetryGapMs 换号重试的间隔
	//
	// 比原来的 5 秒短：既然换号就能成，没必要等太久。
	// 留 1 秒只是避免同一秒连续打（上游可能按秒限流）。
	traeCheckinBusyRetryGapMs = 1000
)

// traeCheckinRetryGap 换号重试间隔（拆成函数便于测试注入）
func traeCheckinRetryGap() time.Duration {
	return time.Duration(traeCheckinBusyRetryGapMs) * time.Millisecond
}

// traeCheckinHeaders 签到两条路由（status / claim）共用的请求头
func traeCheckinHeaders(token, deviceID string) []HeaderKV {
	h := []HeaderKV{
		{"Content-Type", "application/json"},
		{"Accept", "application/json"},
		{"Authorization", "Cloud-IDE-JWT " + token},
		{"X-Ide-Token", token},
		{"User-Agent", "Mozilla/5.0"},
		{"Origin", "https://www.trae.cn"},
		{"Referer", "https://www.trae.cn/"},
	}
	if deviceID != "" {
		h = append(h, HeaderKV{"X-Device-Id", deviceID})
	}
	return h
}

// traeCheckinHeadersFor 该账号签到请求头（设备参数与聊天链路同一套）
func (a *App) traeCheckinHeadersFor(cred map[string]any, token, deviceID string, accountKey ...string) []HeaderKV {
	h := traeCheckinHeaders(token, deviceID)
	for _, kv := range a.traeIdentityHeaders(cred, accountKey...) {
		if strings.EqualFold(kv.Name, "x-device-id") {
			continue
		}
		h = append(h, kv)
	}
	return h
}

// traeNewCheckinDevice 生成一个全新的 16 位纯数字设备号
func traeNewCheckinDevice() string {
	// 首位 1-9，其余 15 位 0-9；必须低于上游 device_id 数值上限
	for {
		buf := make([]byte, 16)
		buf[0] = byte('1' + rand.Intn(9))
		for i := 1; i < 16; i++ {
			buf[i] = byte('0' + rand.Intn(10))
		}
		if traeDeviceIDInRange(string(buf)) {
			return string(buf)
		}
	}
}

// traeNewUniqueCheckinDevice 生成一个未被其它账号占用的新设备号（换号时用）
func (a *App) traeNewUniqueCheckinDevice(accountKey string) string {
	for i := 0; i < 8; i++ {
		d := traeNewCheckinDevice()
		if d == "" || a.traeDeviceUsedByOther(d, accountKey) {
			continue
		}
		return d
	}
	return traeNewCheckinDevice()
}

// traeDeviceUsedByOther 该设备号是否已被其它账号占用
func (a *App) traeDeviceUsedByOther(deviceID, accountKey string) bool {
	if a == nil || a.DB == nil || deviceID == "" {
		return false
	}
	row, err := a.DB.QueryRow(
		"SELECT COUNT(*) AS c FROM relay_account_state WHERE device_machine = ? AND account_key <> ?",
		deviceID, accountKey)
	if err != nil || row == nil {
		return false
	}
	return intOf(row, "c") > 0
}

// traeCheckinDeviceValid 设备号形状是否合法（16 位纯数字）
//
// 提前校验能省一次注定失败的请求，也能在日志里说清「是号不对」而不是
// 「上游拒绝了」——这两种情况的排查方向完全不同。
func traeCheckinDeviceValid(dev string) bool {
	if len(dev) != 16 {
		return false
	}
	for i := 0; i < len(dev); i++ {
		if dev[i] < '0' || dev[i] > '9' {
			return false
		}
	}
	return true
}

// traeCheckinStaleDevice 该业务码是否表示「这个设备号已经用过」
//
// 9074 与 9095 都可能是「号已用掉」，区别只在上游这次用哪个措辞。
// 两者都值得换一个新号再试。
func traeCheckinStaleDevice(code int) bool {
	return code == traeCheckinBusyCode || code == traeCheckinDeviceAlreadyCode
}

// traeCheckinCodeHint 把业务码翻成「该怎么办」的一句话
//
// 只说「失败」会让管理员去重登账号，而多数情况根本不需要。
func traeCheckinCodeHint(code int) string {
	switch code {
	case traeCheckinBusyCode:
		return "（该设备号今天已用过，已自动换号重试仍未成功，稍后再试即可，不用重登账号）"
	case traeCheckinDeviceAlreadyCode:
		return "（该设备今天已签到；已自动换号重试仍未成功）"
	case traeCheckinAuthFailedCode:
		return "（token 失效或账号被风控，请在桌面端 Trae 重新登录后重新导出凭据）"
	case traeCheckinParamErrorCode:
		return "（设备号缺失或格式不对：上游要求 16 位纯数字）"
	}
	return ""
}

// traePersistCheckinDevice 把签到换出来的新设备号写回该账号的设备覆盖档
func (a *App) traePersistCheckinDevice(accountKey, deviceID string) {
	if accountKey == "" || deviceID == "" || !traeCheckinDeviceValid(deviceID) {
		return
	}
	sources := map[int]bool{}
	if rows, err := a.DB.Query(
		"SELECT DISTINCT source_id FROM relay_account_state WHERE account_key = ?", accountKey); err == nil {
		for _, r := range rows {
			if sid := intOf(r, "source_id"); sid > 0 {
				sources[sid] = true
			}
		}
	}
	// 还没有状态行（首次签到就换号）时按密钥表定位来源，否则新号不会落库。
	if len(sources) == 0 {
		if rows, err := a.DB.Query(
			"SELECT DISTINCT source_id FROM source_keys WHERE account_key = ?", accountKey); err == nil {
			for _, r := range rows {
				if sid := intOf(r, "source_id"); sid > 0 {
					sources[sid] = true
				}
			}
		}
	}
	for sid := range sources {
		_ = a.RelayStateUpsert(sid, accountKey, map[string]any{
			"device_machine": deviceID,
			"device_session": deviceID,
		})
	}
	// 覆盖档有 10 秒缓存，写完必须失效，否则紧接着的 status 查询还读旧号
	RelayDeviceOverrideClear(accountKey)
}
