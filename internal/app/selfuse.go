// 自用模式（self_use_mode）——把站点从「对外运营」切换为「自用/小圈子」形态。
//
// 职责：单一来源地判定「哪些功能在自用模式下不存在」，供 httpsrv 的
// 路由层与静态页层统一收口。业务逻辑本身一行都不改，只是让入口不可达。
//
// 为什么集中在这里而不是散在各 handler 里：
//
//	收口点越少越不容易漏。前端页面、后端接口、静态文件三类入口都在
//	httpsrv 层各有一个统一的「是否放行」判断，任一新增路由只要走这条
//	判断就自动受开关约束，不会出现「页面 404 了但接口还能调」的分裂。
//
// 开关语义：settings.self_use_mode = "1" 开启，其它值/缺失 = 关闭（默认关）。
// 关闭时本模块的所有判定都返回 false，行为与改造前完全一致。
package app

// SettingSelfUseMode 自用模式开关（settings 表键名）
const SettingSelfUseMode = "self_use_mode"

// SelfUseModeOn 当前是否处于自用模式
//
// 用 SettingGet 而非缓存副本：SettingPut 会立即失效缓存，所以管理员在
// 后台一开，下一次请求就生效，不必重启。
func (a *App) SelfUseModeOn() bool {
	return a.SettingGet(SettingSelfUseMode, "0") == "1"
}

// selfUseHiddenRoutes 自用模式下**不存在**的用户端接口路由。
//
// 这些路由在自用模式下统一返回 404（而非 403/400），因为 404 才表示
// 「这个功能不存在」；403 会暴露「有功能但你没权限」，等于告诉探测者
// 这里原本有余额/注册系统。
var selfUseHiddenRoutes = map[string]bool{
	// 注册：自用模式没有开放注册的概念
	"register":        true,
	"register_status": true,
	// 资金：余额、钱包、流水、卡密兑换、密钥封顶
	"balance":       true,
	"wallet":        true,
	"wallet_day":    true,
	"wallet_redeem": true,
	"key_quota":     true,
	// 签到：签到与赠送额度绑在一起，属于运营侧功能
	"checkin_status": true,
	"checkin":        true,
}

// SelfUseHidesRoute 该用户端路由在自用模式下是否应视为不存在
func SelfUseHidesRoute(route string) bool {
	return selfUseHiddenRoutes[route]
}

// selfUseHiddenPages 自用模式下**不存在**的用户端页面（路径 → 说明）。
//
// 路径是站内绝对路径，与用户实际访问的 URL 一致，便于直接访问时精确匹配。
var selfUseHiddenPages = map[string]bool{
	"/user/register.html": true, // 注册页
	"/user/wallet.html":   true, // 钱包（余额/流水/兑换）
	"/user/tokens.html":   true, // 卡密兑换
}

// SelfUseHidesPage 该页面路径在自用模式下是否应视为不存在
//
// 入参用 r.URL.Path（已清洗的绝对路径）。这里只做精确匹配：
// 隐藏的都是确定的单页，不做前缀匹配，避免误伤 /user/index.html 之类。
func SelfUseHidesPage(path string) bool {
	return selfUseHiddenPages[path]
}

// selfUseHiddenAdminMenus 自用模式下管理端应隐藏的菜单/页面。
//
// 管理端同样要「看不出端倪」：卡密、费率定价这类纯运营功能在自用场景
// 没有意义，留着反而暴露「这站原本对外运营」。
var selfUseHiddenAdminPages = map[string]bool{
	"/yqapi/prices.html": true, // 费率定价
	"/yqapi/redeem.html": true, // 卡密
}

// SelfUseHidesAdminPage 该管理端路径在自用模式下是否应视为不存在
func SelfUseHidesAdminPage(path string) bool {
	return selfUseHiddenAdminPages[path]
}

// selfUseHiddenAdminRoutes 自用模式下不存在**或**应返回空数据的管理端路由。
//
// 这里比用户端克制：管理端大部分路由仍要能用（用户管理、日志、渠道），
// 只把「纯付费运营」相关的隐藏掉。
var selfUseHiddenAdminRoutes = map[string]bool{
	"billing":     true, // 财务总览
	"redeem":      true, // 卡密列表
	"redeem_save": true,
	"redeem_del":  true,
}

// SelfUseHidesAdminRoute 该管理端路由在自用模式下是否应视为不存在
func SelfUseHidesAdminRoute(route string) bool {
	return selfUseHiddenAdminRoutes[route]
}
