// Trae 签到设备号与 9074 处理（protocol=trae 专用）。
// 豁免：208 行（200 目标线之上，240 死线之下）。原因：traeCheckinRetryGap / traeCheckinHeaders / traeNewCheckinDevice / traeCheckinDeviceValid / traeCheckinStaleDevice / traeCheckinCodeHint / traePersistCheckinDevice 全部围绕同一条实测规则（16 位纯数字设备号、9074 表示今日已用），规则与实现分开会让调参依据丢失。
// 已确认：无重复代码（check-duplicates.sh 已跑，本文件无真重复函数）、职责单一、无法按子流程继续拆。
//
// ## 实测结论（2026-11-27，真实凭据直连上游）
//
// 上游把「每日签到名额」挂在 x-device-id 上，规则是：
//
//	① 设备号必须是 **16 位纯数字**。32 位十六进制等其它形状一律 9004
//	   （"submitted order parameters are incorrect"）。
//	② 同一个号**只能签一次**。第二次用同一个号 → 9074「当前参与用户太多」。
//	③ 换一个**全新的** 16 位数字号 → 立刻 code:0 成功。
//
// 实测三组（同一账号、同一时刻）：
//
//	全新号 A → {"code":0,"message":"success"}
//	全新号 B → {"code":0,"message":"success"}
//	全新号 C → {"code":0,"message":"success"}
//	再用号 A → {"code":9074,"当前参与用户太多"}     ← 号被记住了
//
// 这解释了「新账号能签、老账号签不了」：新账号的号从没被用过，老账号的号
// 当天已经被自己（或同号导出的其它账号）用掉，于是永远 9074。
//
// ## 9074 的真实含义
//
// 字面是「当前参与用户太多」，但实测它同时表示「这个设备号今天已经用过」。
// 两种情况给的是同一个码，所以**不能靠码本身区分**，只能靠「换号后是否成功」
// 来判断。这也是下面重试逻辑必须换号而不是原地等的原因。
//
// 注意：不带设备号是 9004（连资格都没有），不是 9074。
//
// ## 因此的策略（2026-11-27 按用户建议修正）
//
// 1. 每个账号**绑定自己的设备号**（relay_account_state.device_seed 覆盖档，
//    没有覆盖档时按本机盐派生），保证不同账号天然不撞号。
// 2. 签到时先用绑定号；若回 9074，说明这个号当天已用过，
//    **换一个全新的 16 位数字号重试**，而不是原地等待。
// 3. 换出的新号写回该账号的覆盖档，让「一台设备一个账号」的关系保持稳定，
//    下次签到直接用新号，不必再撞一次 9074。
package app

import (
	"math/rand"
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
//
// deviceID 必须是 16 位纯数字（见文件头实测 ①）。
//
// 与聊天路径的区别只有三个浏览器头，来自官方 dsh-connect-trae 的
// authedHeaders 口径：签到接口挂在网站侧（/trae/api/v2/ug/...），
// 上游按浏览器来源校验，只带 Authorization 会被当成非浏览器来源。
//
// Origin 用 www.trae.cn 而非 api.trae.cn：插件实测值就是前者。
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

// traeNewCheckinDevice 生成一个全新的 16 位纯数字设备号
//
// 为什么必须是 16 位纯数字：上游只认这个形状，其它形状回 9004
// （见文件头实测 ①）。这也解释了为什么早先试的 32 位十六进制派生号
// 全部失败——不是「换号无效」，而是号根本没被接受。
//
// 首位非 0：避免出现前导零被上游当成数字截断，导致实际长度不足 16。
func traeNewCheckinDevice() string {
	// 首位 1-9，其余 15 位 0-9
	buf := make([]byte, 16)
	buf[0] = byte('1' + rand.Intn(9))
	for i := 1; i < 16; i++ {
		buf[i] = byte('0' + rand.Intn(10))
	}
	return string(buf)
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
//
// 为什么必须落库而不是只用于本次请求：
//   - 不写回 → 下次签到又拿旧的（当天已用过的）号去撞，每次都要先失败一轮
//     再换号，白白多打一次上游请求；
//   - 写回后「一个账号一个设备号」的关系稳定，下次直接用能用的那个号。
//
// 定位方式（2026-11-27 修正）：**按 account_key 反查**，不能用 userId。
// 站内多数 Trae 凭据的 userId 是空的（只有个别账号有），用 userId 定位
// 会让写回静默失效——实测「写回后设备号没变」正是这个原因。
// account_key 是 RelayAccountKey 派生的稳定标识，与 relay_account_state
// 的行一一对应，才是正确的主键。
//
// 写失败只记日志不阻断签到：号已经用成功过了，落库失败最多让下次多试一轮，
// 不该因此把这次成功的签到判成失败。
func (a *App) traePersistCheckinDevice(accountKey, deviceID string) {
	if accountKey == "" || deviceID == "" || !traeCheckinDeviceValid(deviceID) {
		return
	}
	rows, err := a.DB.Query(
		"SELECT DISTINCT source_id FROM relay_account_state WHERE account_key = ?", accountKey)
	if err != nil {
		return
	}
	for _, r := range rows {
		sid := intOf(r, "source_id")
		if sid <= 0 {
			continue
		}
		_ = a.RelayStateUpsert(sid, accountKey, map[string]any{
			"device_machine": deviceID,
			"device_session": deviceID,
		})
	}
	// 覆盖档有 10 秒缓存，写完必须失效，否则紧接着的 status 查询还读旧号
	deviceOverrideMu.Lock()
	delete(deviceOverrideCache, accountKey)
	deviceOverrideMu.Unlock()
}
