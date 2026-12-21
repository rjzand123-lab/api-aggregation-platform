// 自用模式（self_use_mode）——把站点从「对外运营」切换为「自用/小圈子」形态。
//
// 详细决策记录已移入知识库与提交说明。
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
// 详细决策记录已移入知识库与提交说明。
const SettingSelfUseBypassFile = "self_use_bypass_file"

// selfUseBypassPath 默认的开关文件路径（相对站点根）
//
// 放在 runtime/ 下：该目录本来就被 static.go 拦截、不对公网输出，
// 不会被探测到，也不会被误当成前端资源。
const selfUseBypassPath = "runtime/self_use_bypass"

// SelfUseBypassActive 是否处于「强制完整形态」
//
// 详细决策记录已移入知识库与提交说明。
func (a *App) SelfUseBypassActive(clientIP string, loopbackViaProxy bool) bool {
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
	// ② 内网来源 IP（复用 urlguard.go 已有的判定，避免两套口径）。
	// loopbackViaProxy（回环+带转发头=本机反代转来的公网请求）不算内网来源，判定见 httpsrv/selfuseguard.go
	if clientIP != "" && !loopbackViaProxy {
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
	"register":               true,
	"register_status":        true,
	"register_send":          true,
	"password_reset_send":    true,
	"password_reset_confirm": true,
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
	// 2026-12-19：自用模式把全部付费/商品/订单/充值入口隐藏（无损切免费）
	"pay_create":        true,
	"pay_balance":       true,
	"pay_status":        true,
	"pay_channels":      true,
	"products_public":   true,
	"plan_pricing":      true,
	"user_orders":       true,
	"pay_repay":         true,
	"pay_cancel":        true,
	"user_refunds":      true,
	"user_refund_apply": true,
	"invite":            true,
}

// SelfUseHidesRoute 该用户端路由在自用模式下是否应视为不存在
func SelfUseHidesRoute(route string) bool {
	return selfUseHiddenRoutes[route]
}

// selfUseHiddenPages 自用模式下**不存在**的用户端页面。
var selfUseHiddenPages = map[string]bool{
	"/user/register.html": true, // 注册页
	"/user/forgot.html":   true, // 找回密码页（注册体系的一部分）
	"/user/wallet.html":   true, // 钱包（余额/流水/兑换）
	"/user/docs.html":     true, // 计费与错误码说明（等级折扣属于运营概念）
	// 模型价格页（2026-11-27）：同属付费运营概念，自用模式下视为不存在
	"/user/model-price.html": true,
	// 价格与计费详情页（2026-11-24 从首页拆出）。
	//
	// 详细决策记录已移入知识库与提交说明。
	"/pricing.html": true,
	// 2026-12-19：自用模式隐藏付费/商品/订单/邀请页面
	"/user/shop.html":   true,
	"/user/orders.html": true,
	"/user/invite.html": true,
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
	// 2026-12-19：订单/商品/定价等付费运营管理路由一并隐藏
	"orders":       true,
	"order_get":    true,
	"products":     true,
	"product_save": true,
	"product_del":  true,
	"prices":       true,
}

// SelfUseHidesAdminRoute 该管理端路由在自用模式下是否应视为不存在
func SelfUseHidesAdminRoute(route string) bool {
	return selfUseHiddenAdminRoutes[route]
}

// selfUseAssetOverrides 自用模式下**换用替代内容**的静态资源。
//
// 详细决策记录已移入知识库与提交说明。
var selfUseAssetOverrides = map[string]string{
	// 用户概览：去掉余额、今日消费、等级徽标与等级提示、余额接口说明
	"/static/js/user-overview.js": "user-overview.js",
	// 概览的其余 4 个分片（2026-11-25 从 user-overview.js 拆出，原文件
	// 414 行 > 200 行硬上限）。自用模式的替代版 user-overview.js 是完全
	// 详细决策记录已移入知识库与提交说明。
	"/static/js/user-overview-hero.js":   "user-overview-shard-stub.js",
	"/static/js/user-overview-cards.js":  "user-overview-shard-stub.js",
	"/static/js/user-overview-panels.js": "user-overview-shard-stub.js",
	"/static/js/user-overview-chart.js":  "user-overview-shard-stub.js",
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
