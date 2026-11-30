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
	"login":               {h: adminLoginHandler, pub: true},
	"trae_login_callback": {h: adminTraeLoginCallbackHandler, pub: true},

	// —— 会话 ——
	"logout": {h: adminLogoutHandler},
	"me":     {h: adminMeHandler, ro: true},

	// —— 仪表盘 ——
	"dashboard": {h: adminDashboardHandler, ro: true},

	// —— 用户 ——
	"users":                  {h: (*Server).adminUsers, ro: true},
	"user_create":            {h: (*Server).adminUsers},
	"user_set_level":         {h: (*Server).adminUsers},
	"user_set_relay_enabled": {h: (*Server).adminUsers},
	"user_toggle":            {h: (*Server).adminUsers},
	"user_reset_pass":        {h: (*Server).adminUsers},
	"user_sources":           {h: (*Server).adminUsers, ro: true},
	"user_batch":             {h: (*Server).adminUsers},

	// —— 用户额度包 ——
	"user_grant_get":   {h: (*Server).adminUserGrant},
	"user_grant_add":   {h: (*Server).adminUserGrant},
	"user_grant_save":  {h: (*Server).adminUserGrant},
	"user_grant_reset": {h: (*Server).adminUserGrant},
	"user_grant_del":   {h: (*Server).adminUserGrant},
	"user_grant_usage": {h: (*Server).adminUserGrant},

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
