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

import (
	"net"
	"os"
	"path/filepath"
	"strings"
)

// SettingSelfUseMode 自用模式开关（settings 表键名）
const SettingSelfUseMode = "self_use_mode"

// SelfUseModeOn 当前是否处于自用模式
//
// 用 SettingGet 而非缓存副本：SettingPut 会立即失效缓存，所以管理员在
// 后台一开，下一次请求就生效，不必重启。
func (a *App) SelfUseModeOn() bool {
	return a.SettingGet(SettingSelfUseMode, "0") == "1"
}

// SettingSelfUseBypassFile 强制完整形态的「开关文件」路径（settings 键）
//
// 语义：该文件**存在**时，无视自用模式，一律按完整形态响应。
// 用于「人在外面、来源 IP 不是内网」时临时切回完整形态。
//
// 为什么用文件而不是设置项：文件可以在宝塔文件管理里新建/删除，
// 不依赖登录后台，也不会因为忘记某个手势而失去入口。
const SettingSelfUseBypassFile = "self_use_bypass_file"

// selfUseBypassPath 默认的开关文件路径（相对站点根）
//
// 放在 runtime/ 下：该目录本来就被 static.go 拦截、不对公网输出，
// 不会被探测到，也不会被误当成前端资源。
const selfUseBypassPath = "runtime/self_use_bypass"

// SelfUseBypassActive 是否处于「强制完整形态」
//
// 两个来源，任一成立即生效：
//  1. 开关文件存在（settings 可自定义路径，缺省 runtime/self_use_bypass）
//  2. 来源 IP 属于内网段（局域网访问时自动完整形态）
//
// clientIP 传空串表示调用方不提供 IP（此时只看文件）。
func (a *App) SelfUseBypassActive(clientIP string) bool {
	// ① 开关文件
	p := strings.TrimSpace(a.SettingGet(SettingSelfUseBypassFile, ""))
	if p == "" {
		p = selfUseBypassPath
	}
	// 只允许相对路径，避免被配置成任意绝对路径去探测文件存在性
	if !strings.HasPrefix(p, "/") {
		if _, err := os.Stat(filepath.Join(a.Cfg.Root, p)); err == nil {
			return true
		}
	}
	// ② 内网来源 IP（复用 urlguard.go 已有的判定，避免两套口径）
	if clientIP != "" {
		if parsed := net.ParseIP(strings.TrimSpace(clientIP)); parsed != nil && isPrivateIP(parsed) {
			return true
		}
	}
	return false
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
	// 用户文档：等级结算机制与折扣属于付费运营概念。
	// 注意这里只隐藏「文档」，/me 路由本身不能隐藏（它是核心接口），
	// 自用模式下 /me 返回的 billing/extra 是空壳（见 usergrantview.go）。
	"docs": true,
	// 模型价格（2026-11-27）：价格是付费运营概念，自用模式下不存在。
	// 与 /user/docs.html 同一口径——那个隐藏了「等级结算机制」，
	// 这个直接列出逐模型单价，不隐藏等于把整套定价表暴露出去。
	"model_prices": true,
}

// SelfUseHidesRoute 该用户端路由在自用模式下是否应视为不存在
func SelfUseHidesRoute(route string) bool {
	return selfUseHiddenRoutes[route]
}

// selfUseHiddenPages 自用模式下**不存在**的用户端页面。
var selfUseHiddenPages = map[string]bool{
	"/user/register.html": true, // 注册页
	"/user/wallet.html":   true, // 钱包（余额/流水/兑换）
	"/user/docs.html":     true, // 计费与错误码说明（等级折扣属于运营概念）
	// 模型价格页（2026-11-27）：同属付费运营概念，自用模式下视为不存在
	"/user/model-price.html": true,
	// 价格与计费详情页（2026-11-24 从首页拆出）。
	//
	// 自用模式下「价格」本身就是不该存在的概念——首页原版是靠
	// selfUseAssetOverrides 里的替代版 index.html 整段移除价格区，
	// 拆分后价格搬到了这个独立页，若不在此隐藏，直接访问
	// /pricing.html 就能看到完整费率，等于绕过了首页的隐藏。
	"/pricing.html": true,
}

// SelfUseHidesPage 该页面路径在自用模式下是否应视为不存在
//
// 入参用 r.URL.Path（已清洗的绝对路径）。只做精确匹配：
// 隐藏的都是确定的单页，不做前缀匹配，避免误伤 /user/index.html 之类。
func SelfUseHidesPage(path string) bool {
	return selfUseHiddenPages[path]
}

// selfUseHiddenAdminRoutes 自用模式下不存在的管理端路由。
var selfUseHiddenAdminRoutes = map[string]bool{
	"billing": true, // 财务总览
	// 用户额外额度：纯付费运营功能（送档位 + token 封顶 + 折扣），
	// 自用模式没有「给某个用户加额度」的概念
	"user_grant_get":   true,
	"user_grant_add":   true,
	"user_grant_save":  true,
	"user_grant_reset": true,
	"user_grant_del":   true,
	"user_grant_usage": true,
	"redeem":           true, // 卡密列表
	"redeem_save":      true,
	"redeem_del":       true,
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
	// 概览的其余 4 个分片（2026-11-25 从 user-overview.js 拆出，原文件
	// 414 行 > 200 行硬上限）。自用模式的替代版 user-overview.js 是完全
	// 自包含的，不引用这些分片，但浏览器仍会把它们下载下来——里面留着
	// 「余额」「今日消费」「等级」「消费金额」字样，等于从侧面暴露本站
	// 原本对外运营。统一替换为空占位（内容无敏感逻辑），故 4 个路径共用
	// 同一份 stub，避免维护 4 份空文件。
	"/static/js/user-overview-hero.js":   "user-overview-shard-stub.js",
	"/static/js/user-overview-cards.js":  "user-overview-shard-stub.js",
	"/static/js/user-overview-panels.js": "user-overview-shard-stub.js",
	"/static/js/user-overview-chart.js":  "user-overview-shard-stub.js",
	// 侧边栏菜单：去掉钱包/用量/注册（用户端）与费率/卡密（管理端）
	"/static/js/sidebar-data.js": "sidebar-data.js",
	// 后台设置页：去掉「自用模式」开关卡片本身
	// （开关留在界面上等于宣告「这里有个东西被藏起来了」）
	"/static/js/admin-settings-routing.js": "admin-settings-routing.js",
	// 日志页金额条（2026-11-28 新增）：日志页本身自用模式仍可用，但
	// 「当前余额 / 今日消费 / 累计消费」属于付费运营概念，必须整份替换。
	// 后端已对自用模式不返回 amounts（userlogs_amounts.go），这里堵的是
	// 「直接访问静态文件仍能看到字样」这条侧信道。
	"/static/js/user-logs-amounts.js": "user-logs-amounts-stub.js",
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
