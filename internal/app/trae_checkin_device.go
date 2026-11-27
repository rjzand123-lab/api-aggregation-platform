// Trae 签到设备号与 9074 处理（protocol=trae 专用）。
//
// ## 上游到底认哪个设备号（2026-11-27 实测结论）
//
// 结论先行：**签到必须用聊天路径那个 16 位纯数字设备号（traeDeviceID），
// 不能另造派生号**。实测三组对照：
//
//	① 账号「雯」今天签到成功后，用它自己的聊天设备号查 status
//	   → {"checked_in":true,"did_checked_in":true}        ← 上游认这个号
//	② 同一账号、改用另造的 32 位十六进制派生号查 status
//	   → {"checked_in":true,"did_checked_in":false}       ← 上游不认
//	③ 拿「雯」的聊天设备号去替另一个账号 claim
//	   → {"code":9095,"当前设备今日已经签到"}              ← 号真的生效了
//
// 也就是说：设备号是签到名额的唯一键，而且上游只接受**已登记过的那个号**。
// 临时换一个陌生号不会「换一台干净设备」，只会被判成陌生来源。
//
// ## 9074「当前参与用户太多」是什么
//
// 不是设备号被拉黑，也不是接口写错了。实测（同一账号、连续多次）：
//
//	带设备号   → 9074（请求被接受，但没抢到名额）
//	不带设备号 → 9004（参数错误，连资格都没有）
//	换 4 种不同设备号 → 全部 9074
//
// 所以 9074 = **这个账号此刻没抢到当日名额**，属于上游侧的限流/排队。
// 唯一能做的是「过一会儿再试」，换设备号没有意义——这一点与官方
// dsh-connect-trae 注释里「换号立刻成功」的描述不同，以本项目实测为准。
//
// ## 那为什么要重试
//
// 名额是别人释放出来的，失败后隔一段时间再试确实可能成功（同一天里
// 站内账号有的成功有的失败，就是排队的表现）。所以保留「隔 5 秒重试 2 次」，
// 但**不换设备号**——换号只会把 9074 换成 9004。
package app

import "time"

const (
	// traeCheckinBusyCode 9074「当前参与用户太多」
	//
	// 语义是「没抢到名额」，不是限流封禁、更不是账号有问题。
	// 与 9095（本设备今天已领）必须分清：前者稍后可重试，后者重试无意义。
	traeCheckinBusyCode = 9074

	// traeCheckinDeviceAlreadyCode 9095「当前设备今日已经签到」
	//
	// 一个设备一天只能签一次。换账号、换 token 都没用，
	// 因为名额挂在设备号上——这正是「同机导出多个账号」时
	// 只有第一个能签的原因。
	traeCheckinDeviceAlreadyCode = 9095

	// traeCheckinAuthFailedCode 1001「无法认证」
	//
	// token 失效或账号被风控，需要重新导出凭据。
	traeCheckinAuthFailedCode = 1001

	// traeCheckinBusyRetries 9074 之后的额外重试次数
	//
	// 取 2：这是「再排一次队」，不是跟上游较劲。次数放大只会让整批签到
	// 更慢（每次运行最多 3 个账号，每个最多多花 10 秒）。
	traeCheckinBusyRetries = 2

	// traeCheckinBusyRetryGapMs 重试间隔
	//
	// 取 5 秒：名额是别人释放出来的，间隔太短只是重复撞墙。
	traeCheckinBusyRetryGapMs = 5000
)

// traeCheckinRetryGap 重试间隔（拆成函数便于测试注入）
func traeCheckinRetryGap() time.Duration {
	return time.Duration(traeCheckinBusyRetryGapMs) * time.Millisecond
}

// traeCheckinHeaders 签到两条路由（status / claim）共用的请求头
//
// deviceID 必须传聊天路径那个 16 位号（见文件头实测结论）。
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
