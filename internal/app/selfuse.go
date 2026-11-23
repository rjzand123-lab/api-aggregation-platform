// 自用模式（self_use_mode）——把站点从「对外运营」切换为「自用/小圈子」形态。
//
// 职责：单一来源地判定「哪些功能在自用模式下不存在」，供 httpsrv 的路由层、
// 静态页层与静态资源层统一收口。业务逻辑本身不改，只让入口不可达。
//
// 三层收口（缺任何一层都会露端倪）：
//
//	① 页面层（static.go）：隐藏页面直接 404
//	② 接口层（userapi.go / adminapi.go）：隐藏路由 404，且与「真不存在」同形状
//	③ 资源层（static.go 的 selfuse 覆盖）：**前端 JS/HTML 本身也要换掉**
//
// 为什么必须有第 ③ 层：
//
//	前端 JS/HTML 是「浏览器必须下载才能运行的源码」。仅靠运行时隐藏（条件
//	分支不渲染），文件内容里仍留着「余额」「钱包」「注册」这些字样——任何人
//	按 F12 或直接访问 /static/js/user-overview.js 都能看到。这不是「藏」，
//	只是「没显示」。
//
//	因此自用模式下，对这些文件下发 static/selfuse/ 下的替代版本（内容已
//	彻底不含相关逻辑），而不是原始文件。
//
// 开关语义：settings.self_use_mode = "1" 开启，其它值/缺失 = 关闭（默认关）。
// 关闭时所有判定返回 false，行为与改造前完全一致。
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

// selfUseHiddenPages 自用模式下**不存在**的用户端页面。
var selfUseHiddenPages = map[string]bool{
	"/user/register.html": true, // 注册页
	"/user/wallet.html":   true, // 钱包（余额/流水/兑换）
	"/user/tokens.html":   true, // 卡密兑换
}

// SelfUseHidesPage 该页面路径在自用模式下是否应视为不存在
//
// 入参用 r.URL.Path（已清洗的绝对路径）。只做精确匹配：
// 隐藏的都是确定的单页，不做前缀匹配，避免误伤 /user/index.html 之类。
func SelfUseHidesPage(path string) bool {
	return selfUseHiddenPages[path]
}

// selfUseHiddenAdminPages 自用模式下管理端应隐藏的页面。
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

// selfUseHiddenAdminRoutes 自用模式下不存在的管理端路由。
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

// selfUseAssetOverrides 自用模式下**换用替代内容**的静态资源。
//
// key = 站内路径，value = static/selfuse/ 下的替代文件名。
//
// 这些文件不能 404（页面会因为缺脚本报错），也不能原样下发（内容里有
// 余额/注册/价格字样）。替代版本是从原文件裁掉相关逻辑后的完整可用版本。
var selfUseAssetOverrides = map[string]string{
	// 用户概览：去掉余额、今日消费、等级徽标与等级提示、余额接口说明
	"/static/js/user-overview.js": "user-overview.js",
	// 侧边栏菜单：去掉钱包/用量/注册（用户端）与费率/卡密（管理端）
	"/static/js/sidebar-data.js": "sidebar-data.js",
	// 后台设置页：去掉「自用模式」开关卡片本身
	// （开关留在界面上等于宣告「这里有个东西被藏起来了」）
	"/static/js/admin-settings-routing.js": "admin-settings-routing.js",
	// 首页：去掉价格区整段与相关导航/FAQ
	"/index.html": "index.html",
}

// SelfUseAssetOverride 该静态资源在自用模式下是否有替代版本
//
// 返回 (替代文件名, true)；无替代返回 ("", false)。
func SelfUseAssetOverride(path string) (string, bool) {
	name, ok := selfUseAssetOverrides[path]
	return name, ok
}
