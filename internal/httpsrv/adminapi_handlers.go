// 管理端 route → 处理器映射（**唯一权威登记**）。
//
// 与用户端同一套表驱动结构（见 userapi_handlers.go 的说明）。改造前管理端
// 有**两处**人工同步的登记：adminapi.go 的 adminRoutes（存在性）与
// adminapi_part2.go 里 150+ 路由的 switch（分发）。漏登 switch 不报错，
// 请求落到 default 回 404「未知接口」。
//
// 2026-11-30 改造时用脚本比对两处差集，查出 3 条**线上已坏**的路由
// （存在性登记了、switch 漏了，而前端都在调）：
//
//	user_set_relay_enabled —— admin-user-settings-actions.js 保存反代开关
//	key_compat_set         —— admin-keys-compat.js 保存字段兼容策略
//	trae_login_complete    —— source-modal-relay-trae-login.js 扫码登录后续
//
// 三条已随本次改造补回。此后「存在但无处可去」结构上不可能发生。
//
// 新增管理端接口 = 在这里加一行。没有第二处要登记。
package httpsrv

import "net/http"

// adminRouteHandler 管理端统一处理器签名
//
// 与用户端同样的 type alias 技巧：method expression 可直接赋值。
type adminRouteHandler = func(s *Server, w http.ResponseWriter, r *http.Request,
	route string, sess *session)

// adminRoute 一条管理端路由的登记
type adminRoute struct {
	// h 处理器（必需）。nil 会被启动期自检拦下。
	h adminRouteHandler
	// ro 只读：允许 GET/HEAD。
	ro bool
	// pub 免登录：在鉴权与 CSRF 之前分发。
	pub bool
}

// adminHandlers 管理端路由表
var adminHandlers = map[string]adminRoute{
	// —— 公开路由：无需登录（pub） ——
	// csrf 给登录页发 token；login 本身；trae_login_callback 是手机扫码后
	// 被跳转回来的地址，既无管理端会话也不可能带 CSRF 头
	// （安全性由 crypto/rand 生成的一次性 state 保证，见 adminapi_part2.go）。
	"csrf":                {h: adminCSRFHandler, ro: true, pub: true},
	// 构建身份探针（2026-12-08）：公开、只读，只回答「这个进程是哪次编译的」。
	// 放在 pub 里是刻意的——接口全 404/401、连后台都进不去的时候，
	// 恰恰最需要问这一句。它不含任何业务数据。
	"version": {h: (*Server).adminVersion, ro: true, pub: true},
	"login":               {h: adminLoginHandler, pub: true},
	"trae_login_callback": {h: adminTraeLoginCallbackHandler, pub: true},

	// —— 会话 ——
	"logout": {h: adminLogoutHandler},
	"me":     {h: adminMeHandler, ro: true},
	// 修改自己的密码（2026-12-07）：非 ro（POST + CSRF），校验旧密码与强度，
	// 成功后踢掉该管理员其它会话并使用户侧旧 Cookie 立即失效。
	"admin_pass_change": {h: (*Server).adminPassChange},

	// —— 仪表盘 ——
	"dashboard": {h: adminDashboardHandler, ro: true},

	// —— 异常交叉分析（2026-12-11）——
	// 三条线索：密钥多网段 / 账号多密钥异网段 / 同段批量注册。
	// 只读：这类判断只输出「值得看一眼的名单」，不自动处置（见 admincross.go 文件头）。
	"cross":      {h: (*Server).adminCross, ro: true},
	"cross_key":  {h: (*Server).adminCross, ro: true},

	// —— 商品库存批量调整 ——
	// 单条商品增删改在 adminapi_handlers_part2.go；批量补货/扣减是
	// 「整货架」动作，语义与风险都不同，独立成文件 adminproducts-bulk.go。
	"product_stock_bulk": {h: adminProductStockBulkHandler},

	// —— 用户 ——
	"users":                  {h: (*Server).adminUsers, ro: true},
	"user_create":            {h: (*Server).adminUsers},
	"user_set_level":         {h: (*Server).adminUsers},
	"user_set_relay_enabled": {h: (*Server).adminUsers},
	"user_toggle":            {h: (*Server).adminUsers},
	// 免限速开关（2026-12-06）：写 users.rpm_unlimited，仅对单个账号生效。
	// 不能复用 user_toggle（那是启用/禁用账号），两者语义完全不同。
	"user_set_rpm_unlimited": {h: (*Server).adminUsers},
	"user_reset_pass":        {h: (*Server).adminUsers},
	"user_sources":           {h: (*Server).adminUsers, ro: true},
	"user_batch":             {h: (*Server).adminUsers},

	// —— 用户额度包 ——
	"user_grant_get":   {h: (*Server).adminUserGrant},
	"user_grant_add":   {h: (*Server).adminUserGrant},
	"user_grant_save":  {h: (*Server).adminUserGrant},
	"user_grant_reset": {h: (*Server).adminUserGrant},
	"user_grant_del":   {h: (*Server).adminUserGrant},
	"user_grant_usage":  {h: (*Server).adminUserGrant},
	// 恢复被「输出异常自动暂停」的额度（2026-12-07）。写操作，非只读。
	"user_grant_resume": {h: (*Server).adminUserGrant},
	// 档位月卡（2026-12-05）：与额度包是两条独立通道，见 adminuserplan.go
	"user_plan_get": {h: (*Server).adminUserPlan},
	"user_plan_add": {h: (*Server).adminUserPlan},
	"user_plan_del": {h: (*Server).adminUserPlan},

	// —— 密钥 ——
	"keys":              {h: (*Server).adminKeys, ro: true},
	"key_create":        {h: (*Server).adminKeys},
	"key_toggle":        {h: (*Server).adminKeys},
	"key_delete":        {h: (*Server).adminKeys},
	"key_type_update":   {h: (*Server).adminKeys},
	"key_ds_toggle":     {h: (*Server).adminKeys},
	"key_rep_toggle":    {h: (*Server).adminKeys},
	"key_prefer_toggle": {h: (*Server).adminKeys},
	"key_batch":         {h: (*Server).adminKeys},
	"key_limit_update":  {h: (*Server).adminKeys},
	// 字段兼容策略（独立文件 adminkeycompat.go）
	"key_compat_set": {h: adminKeyCompatSetHandler},
}

// registerAdminRoutes 把一张「分表」合并进上面的权威表 adminHandlers。
//
// 为什么需要这个函数：Go 不允许把一个 map 字面量拆到两个文件，而本表有
// 150+ 条路由、单文件放不下（240 行死线）。分表文件各自在 init() 里调用
// 本函数合并，**合并点必须跟着分表文件走**——2026-11-30 拆表时把合并写在
// 主文件却漏了这段代码，导致分表整张（123 条路由）没人合并，线上一律回
// 404「未知接口」。教训：新增分表时，分表文件自己带一行 init 合并，不要
// 依赖主文件记得它。
//
// 两条校验都是 fail fast（与 userHandlers 的 nil 自检同一策略）：
//   - 重名：两条登记抢同一 route，属编码错误
//   - nil 处理器：登记了却没有去处，静默放行等于「接口存在但永远 500」
func registerAdminRoutes(part map[string]adminRoute) {
	for route, e := range part {
		if _, dup := adminHandlers[route]; dup {
			panic("adminHandlers: route " + route + " 重复登记（主表与分表各一条）")
		}
		if e.h == nil {
			panic("adminHandlers: route " + route + " 没有处理器（登记了却没有去处）")
		}
		adminHandlers[route] = e
	}
}
