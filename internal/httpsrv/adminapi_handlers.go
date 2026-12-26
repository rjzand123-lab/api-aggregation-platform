// 管理端 route → 处理器映射（**唯一权威登记**）。
// 详细决策记录已移入知识库与提交说明。
package httpsrv

import (
	"net/http"
)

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
	// perm 显式权限点（如 "keys:write"）。空则按 ro / 路由名推导，
	// 由 app.PermForRoute 给出（权限点白名单的唯一定义源）。
	perm string
}

// permCode 本条路由生效的权限点（显式 perm 优先、按 ro/路由名推导兜底）。
// 返回空串表示既未标注也推不出来，启动自检必须 panic（见 assertAdminPerms）。
func (e adminRoute) permCode(route string) string {
	return adminPermForRoute(route, e)
}

// adminHandlers 管理端路由表
var adminHandlers = map[string]adminRoute{
	// —— 公开路由：无需登录（pub） ——
	// csrf 给登录页发 token；login 本身；trae_login_callback 是手机扫码后
	// 被跳转回来的地址，既无管理端会话也不可能带 CSRF 头
	// （安全性由 crypto/rand 生成的一次性 state 保证，见 adminapi_part2.go）。
	"csrf": {h: adminCSRFHandler, ro: true, pub: true},
	// 构建身份探针（2026-12-08）：公开、只读，只回答「这个进程是哪次编译的」。
	// 放在 pub 里是刻意的——接口全 404/401、连后台都进不去的时候，
	// 恰恰最需要问这一句。它不含任何业务数据。
	"version":             {h: (*Server).adminVersion, ro: true, pub: true},
	"login":               {h: adminLoginHandler, pub: true},
	"trae_login_callback": {h: adminTraeLoginCallbackHandler, pub: true},

	// —— 会话 ——
	// 三条自身会话路由不走 RBAC（退出/改自己密码/看自己），由 adminperm.go 的
	// adminSelfServedRoutes 跳过校验；perm 标 admin:read 仅供启动自检推导。
	"logout":            {h: adminLogoutHandler, perm: "admin:read"},
	"me":                {h: adminMeHandler, ro: true, perm: "admin:read"},
	"admin_pass_change": {h: (*Server).adminPassChange, perm: "admin:read"},

	// —— 仪表盘 ——
	"dashboard": {h: adminDashboardHandler, ro: true},

	// —— 异常交叉分析（2026-12-11）——
	// 三条线索：密钥多网段 / 账号多密钥异网段 / 同段批量注册。
	// 只读：这类判断只输出「值得看一眼的名单」，不自动处置（见 admincross.go 文件头）。
	"cross":     {h: (*Server).adminCross, ro: true},
	"cross_key": {h: (*Server).adminCross, ro: true},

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
	"user_grant_usage": {h: (*Server).adminUserGrant},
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
	// 阶段 7 T7.4：密钥访问控制（IP 白/黑名单、模型/源权限、并发/TPM）
	"key_access_get":    {h: (*Server).adminKeys, ro: true},
	"key_access_update": {h: (*Server).adminKeys},
	// 字段兼容策略（独立文件 adminkeycompat.go）
	"key_compat_set": {h: adminKeyCompatSetHandler},
}

// registerAdminRoutes 把一张「分表」合并进上面的权威表 adminHandlers。
// 详细决策记录已移入知识库与提交说明。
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

// ---- 合并自 adminapi_handlers_part2.go ----

// 管理端路由表（续）：日志 / 资金 / 价格 / 卡密 / 源 / 源测试 / 源密钥 / 模型 / 反代。
// 每张分表在本文件定义、在 init() 合并进 adminHandlers（重名即 panic）。
// 后续扩展表见 adminapi_handlers_part3.go；新增接口按业务域挑一张表加一行。

var adminHandlersPart2 = map[string]adminRoute{
	// —— 日志 ——
	"logs":         {h: (*Server).adminLogs, ro: true},
	"logs_session": {h: (*Server).adminLogs, ro: true},
	// 订单列表（2026-12-05）：只读 pay_orders，不写库、不打平台。
	// 手动「同步查单」是另一条路由——列表页刷新不该有副作用。
	"pay_orders": {h: adminPayOrdersHandler, ro: true},
	// 订单清理（2026-12-06）：未支付/未知状态可清，**PAID 永不删**。
	// preview=1 只返回统计不删行；all=1 清空全部未支付。见 adminpayorders_purge.go。
	"pay_orders_purge": {h: adminPayOrdersPurgeHandler},
	// 退款审核（2026-12-07）：list 只读；review 是写（改订单状态 + 作废额度），
	// 不标 ro —— 非 ro 路由由 adminapi.go 的 checkAdmin 强制 CSRF + 只允许 POST。
	// 通过时**不自动调支付渠道退款**，见 adminrefund.go 文件头。
	"refund_list":   {h: adminRefundHandler, ro: true},
	"refund_review": {h: adminRefundHandler},
	// 站内公告（2026-12-06）：list 只读；save/delete 写库，不标 ro。
	"announcement_list":   {h: adminAnnouncementHandler, ro: true},
	"announcement_save":   {h: adminAnnouncementHandler},
	"announcement_delete": {h: adminAnnouncementHandler},
	// 页面内容（2026-12-06）：list/get 只读；save/toggle 写库并失效缓存。
	// 正文不进列表，点开再走 content_get，见 admincontent.go 头注释。
	"content_list":   {h: adminContentHandler, ro: true},
	"content_get":    {h: adminContentHandler, ro: true},
	"content_save":   {h: adminContentHandler},
	"content_toggle": {h: adminContentHandler},
	// 数据表访问频率（2026-12-06）：进程内存计数，纯只读、不查库。
	// 用途是用真实数据决定后续优化优先级（DB 账号无 performance_schema 权限）。
	"table_stats": {h: (*Server).adminTableStats, ro: true},
	// 日志清理是审计域的写操作（前缀 log_ 会先归到 settings，这里显式标正）
	"logs_purge":  {h: (*Server).adminLogs, perm: "audit:write"},
	"log_payload": {h: (*Server).adminLogs, ro: true},

	// —— 资金 ——
	"balance_adjust":  {h: (*Server).adminBilling},
	"balance_logs":    {h: (*Server).adminBilling, ro: true},
	"key_quotas":      {h: (*Server).adminBilling, ro: true},
	"key_quota_set":   {h: (*Server).adminBilling},
	"balance_convert": {h: (*Server).adminBilling},
	// 资金账本：纯只读（前端 admin-user-billing-audit.js 用 GET）
	"audit_logs": {h: adminAuditLogsHandler, ro: true},
	// 阶段 6 对账域：执行对账 / 记录 / 异常列表 / 异常处理（见 adminreconcile.go）
	"reconcile_run":       {h: (*Server).adminReconcile},
	"reconcile_runs":      {h: (*Server).adminReconcile, ro: true},
	"finance_anomalies":   {h: (*Server).adminReconcile, ro: true},
	"finance_anomaly_fix": {h: (*Server).adminReconcile},

	// —— 价格 ——
	"price_list": {h: (*Server).adminPrices, ro: true},
	// 定价换算基准（只读）：后台建额度包时的换算必须与用户端同一份基准价，
	// 否则「后台按 A 算、用户看到 B 算」——见 planpricing.go 的说明。
	"plan_pricing":       {h: (*Server).adminPlanPricing, ro: true},
	"price_save":         {h: (*Server).adminPrices},
	"price_delete":       {h: (*Server).adminPrices},
	"billing_switch":     {h: (*Server).adminPrices},
	"price_group_save":   {h: (*Server).adminPrices},
	"price_group_assign": {h: (*Server).adminPrices},
	"price_models":       {h: (*Server).adminPrices, ro: true},

	// —— 卡密 ——
	"redeem_create": {h: (*Server).adminRedeem},
	"redeem_list":   {h: (*Server).adminRedeem, ro: true},
	"redeem_void":   {h: (*Server).adminRedeem},
	"redeem_delete": {h: (*Server).adminRedeem},

	// —— 源 ——
	"sources":       {h: (*Server).adminSources, ro: true},
	"source_save":   {h: (*Server).adminSources},
	"source_delete": {h: (*Server).adminSources},
	"source_toggle": {h: (*Server).adminSources},
	"source_clone":  {h: (*Server).adminSources},

	// —— 源测试 ——
	"source_fetch_models":       {h: (*Server).adminSourceTest},
	"alipay_catalog":            {h: (*Server).alipayCatalog},
	"source_test":               {h: (*Server).adminSourceTest},
	"source_health":             {h: (*Server).adminSourceHealth, ro: true},
	"import_measured_budget":    {h: (*Server).adminImportMeasuredBudget},
	"source_key_test":           {h: (*Server).adminSourceTest},
	"balance":                   {h: (*Server).adminSourceTest, ro: true},
	"source_speed_test":         {h: (*Server).adminSourceTest},
	"source_probe_thinking":     {h: (*Server).adminSourceTest},
	"source_probe_input_budget": {h: (*Server).adminSourceTest},

	// —— 源密钥 ——
	// list 只读；toggle / toggle_all 是写操作，**不登记 ro**
	"source_key_list":        {h: adminSourceKeyManageHandler, ro: true},
	"source_key_toggle":      {h: adminSourceKeyManageHandler},
	"source_keys_toggle_all": {h: adminSourceKeyManageHandler},
	"source_keys_reveal":     {h: adminSourceKeyManageHandler},

	// —— 模型 ——
	"models":       {h: (*Server).adminModels, ro: true},
	"model_save":   {h: (*Server).adminModels},
	"model_toggle": {h: (*Server).adminModels},

	// —— 反代账号 ——
	"relay_checkin_save":     {h: (*Server).adminRelayAccount},
	"relay_checkin_all":      {h: (*Server).adminRelayAccount},
	"relay_credits_refresh":  {h: (*Server).adminRelayAccount},
	"relay_account_export":   {h: (*Server).adminRelayAccount, ro: true},
	"relay_account_import":   {h: (*Server).adminRelayAccount},
	"relay_device_reset":     {h: (*Server).adminRelayAccount},
	"relay_device_clear":     {h: (*Server).adminRelayAccount},
	"relay_device_get":       {h: (*Server).adminRelayAccount},
	"relay_credits_settings": {h: (*Server).adminRelayAccount, ro: true},
	"relay_checkin_settings": {h: (*Server).adminRelayAccount, ro: true},
	"relay_wb_thinking":      {h: (*Server).adminRelayAccount, ro: true},
	"relay_qoder_settings":   {h: (*Server).adminRelayAccount, ro: true},

	// —— 反代探测扩展 ——
	"relay_probe":        {h: (*Server).adminRelayProbeExtra},
	"trae_cred_parse":    {h: (*Server).adminRelayProbeExtra},
	"trae_models_import": {h: (*Server).adminRelayProbeExtra},

	// —— 反代上游 ——
	"wb_protocols":        {h: (*Server).adminRelay, ro: true},
	"wb_fetch_models":     {h: (*Server).adminRelay},
	"wb_credits":          {h: (*Server).adminRelay, ro: true},
	"relay_refresh_all":   {h: (*Server).adminRelayRefreshAll},
	"wb_checkin":          {h: (*Server).adminRelay},
	"wb_benefits":         {h: (*Server).adminRelay, ro: true},
	"wb_benefit_claim":    {h: (*Server).adminRelay},
	"wb_draw_image":       {h: (*Server).adminRelay},
	"wb_video_submit":     {h: (*Server).adminRelay},
	"wb_video_poll":       {h: (*Server).adminRelay},
	"wb_web_search":       {h: (*Server).adminRelay, ro: true},
	"wb_login_start":      {h: (*Server).adminRelay},
	"wb_login_poll":       {h: (*Server).adminRelay},
	"wb_probe_effort":     {h: (*Server).adminRelay, ro: true},
	"wb_model_tps":        {h: (*Server).adminRelay},
	"wb_model_probe":      {h: (*Server).adminRelay},
	"trae_probe":          {h: (*Server).adminRelay, ro: true},
	"trae_credits":        {h: (*Server).adminRelay, ro: true},
	"trae_checkin":        {h: (*Server).adminRelay},
	"trae_rates":          {h: (*Server).adminRelay, ro: true},
	"trae_draw_image":     {h: (*Server).adminRelay},
	"trae_test_account":   {h: (*Server).adminRelay},
	"trae_login_start":    {h: (*Server).adminRelay},
	"trae_login_poll":     {h: (*Server).adminRelay},
	"trae_login_complete": {h: (*Server).adminRelay},
}

// init 把本分表合并进权威表 adminHandlers；谁定义表谁负责注册，避免漏合并导致路由 404。
func init() {
	registerAdminRoutes(adminHandlersPart2)
}

// ---- 合并自 adminapi_handlers_part3.go ----

// 管理端路由表（续二）：反代厂商 / 设置扩展 / 商品 / 贡献与评级 / 用户绑定 /
// 详细决策记录已移入知识库与提交说明。

// adminHandlersPart3 管理端路由表第三部分
var adminHandlersPart3 = map[string]adminRoute{
	// —— 反代厂商 ——
	"qoder_pat_login":       {h: (*Server).adminRelayProviders},
	"qoder_oauth_begin":     {h: (*Server).adminRelayProviders},
	"qoder_oauth_poll":      {h: (*Server).adminRelayProviders, ro: true},
	"qoder_probe":           {h: (*Server).adminRelayProviders, ro: true},
	"qoder_credits":         {h: (*Server).adminRelayProviders, ro: true},
	"qoder_checkin":         {h: (*Server).adminRelayProviders},
	"qoder_web_search":      {h: (*Server).adminRelayProviders, ro: true},
	"qoder_image_search":    {h: (*Server).adminRelayProviders, ro: true},
	"qoder_draw_image":      {h: (*Server).adminRelayProviders},
	"qoder_video_submit":    {h: (*Server).adminRelayProviders},
	"qoder_video_poll":      {h: (*Server).adminRelayProviders, ro: true},
	"qwencode_device_start": {h: (*Server).adminRelayProviders},
	"qwencode_device_poll":  {h: (*Server).adminRelayProviders},
	"kiro_device_start":     {h: (*Server).adminRelayProviders},
	"kiro_device_poll":      {h: (*Server).adminRelayProviders},
	"geminicli_creds_check": {h: (*Server).adminRelayProviders, ro: true},
	"geminicli_probe":       {h: (*Server).adminRelayProviders, ro: true},
	"iflow_probe":           {h: (*Server).adminRelayProviders, ro: true},
	"doubao_creds_check":    {h: (*Server).adminRelayProviders, ro: true},
	"doubao_probe":          {h: (*Server).adminRelayProviders, ro: true},

	// —— 设置扩展 ——
	"rpm_settings":     {h: (*Server).adminSettingsExt, ro: true},
	"rpm_set":          {h: (*Server).adminSettingsExt},
	"quality_settings": {h: (*Server).adminSettingsExt, ro: true},
	"quality_set":      {h: (*Server).adminSettingsExt},
	"probe_logs":       {h: (*Server).adminSettingsExt, ro: true},
	"payload_settings": {h: (*Server).adminSettingsExt, ro: true},
	"payload_set":      {h: (*Server).adminSettingsExt},
	// 客户端身份句改写：按渠道勾选（默认全部反代渠道开启）
	"prompt_unflag_settings": {h: (*Server).adminSettingsExt, ro: true},
	"prompt_unflag_set":      {h: (*Server).adminSettingsExt},
	// 用户自建渠道：是否进入平台调度 + 账号主收益比例（默认都不启用）
	"user_source_settings": {h: (*Server).adminSettingsExt, ro: true},
	"user_source_set":      {h: (*Server).adminSettingsExt},
	"cdn_settings":         {h: (*Server).adminSettingsExt, ro: true},
	"cdn_set":              {h: (*Server).adminSettingsExt},
	"debug_clear_log":      {h: (*Server).adminSettingsExt},
	// 前端 JS 报错落盘（2026-12-08）：调试浮层里的「前端 JS 报错」刷新即丢，
	// 这条路由让它进 debug.log，刷新/换页/换设备后仍能查。见 debuglog_client.go。
	"debug_report":           {h: adminDebugReportHandler},
	"debug_logic":            {h: adminDebugLogicHandler},
	"debug_log":              {h: (*Server).adminSettingsExt, ro: true},
	"log_retention_settings": {h: (*Server).adminSettingsExt, ro: true},
	"log_retention_set":      {h: (*Server).adminSettingsExt},
	"log_purge_now":          {h: (*Server).adminSettingsExt},
	"holiday_settings":       {h: (*Server).adminSettingsExt, ro: true},
	"holiday_set":            {h: (*Server).adminSettingsExt},
	// 在线支付配置（2026-12-03）：商户号 / 签名密钥 / 回调地址。
	// pay_settings 只读（密钥脱敏），pay_set 写入。
	"pay_settings": {h: (*Server).adminSettingsExt, ro: true},
	"pay_set":      {h: (*Server).adminSettingsExt},
	// 额度包用尽口径（2026-12-06）：产品规则级配置，写入口只此一处。
	// settings 只读（含累计分歧计数），set 写入 0/1。
	"part_exhaust_settings": {h: (*Server).adminSettingsExt, ro: true},
	"part_exhaust_set":      {h: (*Server).adminSettingsExt},
	// 额度包计算参数（2026-12-11）：三档基准 + 四档倍率 + 估算比例 + 自定义上下限。
	// settings 只读（当前值 + 出厂默认值 + 影响面说明），set 白名单写入。
	"plan_params_settings": {h: (*Server).adminSettingsExt, ro: true},
	"plan_params_set":      {h: (*Server).adminSettingsExt},
	// 按当前参数重算在售商品额度（2026-12-11）：手动动作，不随保存自动跑。
	"plan_recalc": {h: (*Server).adminSettingsExt},

	// —— 内容安全检测（2026-12-08）——
	// 人机恋 / 破甲 / 用 AI 做违法的事，在**发上游之前**同步判定。
	// 范围可全站，也可细化到「某个源的某个档位的某个账号」（见 app/moderation.go）。
	// settings/records 只读；set 是写操作（POST + CSRF）。
	"moderation_settings": {h: adminModerationHandler, ro: true},
	"moderation_set":      {h: adminModerationHandler},
	"moderation_records":  {h: adminModerationHandler, ro: true},
	// 单条留证请求体（2026-12-09）：违规记录表「查看」按钮用。
	"moderation_record": {h: adminModerationHandler, ro: true},
	// 规则清单与自测（2026-12-08）：都只读——自测不落盘、不影响任何用户，
	// 只是把 ScanModeration 的结果摊开给管理员看。
	"moderation_rules":    {h: adminModerationHandler, ro: true},
	"moderation_selftest": {h: adminModerationHandler, ro: true},
	// 留证保留期与清理（2026-12-09）：证据不能无限涨，也不能自己消失——
	// 保留期默认 15 天（= 用户端申诉期），清理只由管理员手动触发或调度兜底。
	"moderation_retention_set": {h: adminModerationHandler},
	"moderation_purge":         {h: adminModerationHandler},
	// 工单（2026-12-09）：管理员处理申诉、查看对应请求、解除 API 暂停。
	"tickets":         {h: adminTicketsHandler, ro: true},
	"ticket_get":      {h: adminTicketsHandler, ro: true},
	"ticket_reply":    {h: adminTicketsHandler},
	"ticket_close":    {h: adminTicketsHandler},
	"ticket_unban":    {h: adminTicketsHandler},
	"ticket_complete": {h: adminTicketsHandler},

	// —— 签到惩罚（证据留痕 + 手动解除）——
	"checkin_penalties":    {h: adminCheckinPenaltyHandler, ro: true},
	"checkin_penalty_lift": {h: adminCheckinPenaltyHandler},

	// —— 商品 ——
	// products_list 只读；其余三条是写操作（不登记 ro）。
	// 上下架不单独开路由：走 product_save 改 enabled，见 adminproducts.go。
	// 批量补货/扣减（product_stock_bulk）登记在主表 adminapi_handlers.go。
	"products_list":   {h: (*Server).adminProducts, ro: true},
	"product_save":    {h: (*Server).adminProducts},
	"product_delete":  {h: (*Server).adminProducts},
	"product_restock": {h: (*Server).adminProducts},

	// —— 贡献与评级 ——
	"contrib_list":       {h: (*Server).adminContrib, ro: true},
	"contrib_approve":    {h: (*Server).adminContrib},
	"contrib_reject":     {h: (*Server).adminContrib},
	"source_rating_list": {h: (*Server).adminContrib, ro: true},
	"source_rating_set":  {h: (*Server).adminContrib},
	// 批量保存评级（独立文件 admincontrib-bulk.go）
	"source_rating_set_bulk": {h: adminSourceRatingSetBulkHandler},

	// —— 用户绑定 ——
	"user_bindings":    {h: adminUserBindingHandler, ro: true},
	"user_binding_del": {h: adminUserBindingHandler},
	"user_binding_add": {h: adminUserBindingHandler},

	// —— 复读熔断 ——
	"repetition_settings": {h: adminRepetitionHandler, ro: true},
	"repetition_set":      {h: adminRepetitionHandler},

	// —— 代理 ——
	"proxy_get":         {h: (*Server).adminProxy, ro: true},
	"proxy_save":        {h: (*Server).adminProxy},
	"mihomo_control":    {h: (*Server).adminProxy},
	"proxy_nodes":       {h: (*Server).adminProxy, ro: true},
	"proxy_node_select": {h: (*Server).adminProxy},
	"account_proxy_get": {h: (*Server).adminProxy, ro: true},
	"account_proxy_set": {h: (*Server).adminProxy},

	// —— 反代列表 ——
	"relay_sources": {h: (*Server).adminRelayList, ro: true},
	"relay_status":  {h: (*Server).adminRelayList, ro: true},

	// —— 基础设置 ——
	"register_status":    {h: (*Server).adminSettings, ro: true},
	"register_set":       {h: (*Server).adminSettings},
	"session_settings":   {h: (*Server).adminSettings, ro: true},
	"session_set":        {h: (*Server).adminSettings},
	"marketing_settings": {h: (*Server).adminSettings, ro: true},
	"marketing_set":      {h: (*Server).adminSettings},
	"naming_settings":    {h: (*Server).adminSettings, ro: true},
	"naming_set":         {h: (*Server).adminSettings},
	"routing_settings":   {h: (*Server).adminSettings, ro: true},
	"routing_set":        {h: (*Server).adminSettings},
	"self_use_set":       {h: (*Server).adminSettings},
	"debug_status":       {h: (*Server).adminSettings, ro: true},
	"debug_set":          {h: (*Server).adminSettings},
	// —— 界面显示（字号档位）——
	// 读写拆在 adminsettings-ui.go；实际生效的 --fs-* 变量由 /ui-scale.css
	// 动态输出（ui-scale.go），本对路由只动 settings.ui_font_scale 一行。
	// —— 本地用户系统（对齐 88 认证平台接口）——
	"user_auth_settings":   {h: (*Server).adminSettingsUserAuth, ro: true},
	"user_auth_set":        {h: (*Server).adminSettingsUserAuth},
	"user_auth_keys":       {h: (*Server).adminSettingsUserAuth, ro: true},
	"user_auth_key_create": {h: (*Server).adminSettingsUserAuth},
	"user_auth_key_rotate": {h: (*Server).adminSettingsUserAuth},
	"user_auth_key_revoke": {h: (*Server).adminSettingsUserAuth},
	"ui_display_settings":  {h: (*Server).adminSettingsUIDisplaySettings, ro: true},
	"ui_display_set":       {h: (*Server).adminSettingsUIDisplaySet},

	// —— 供应商 / 模型注册中心 / 模型绑定（阶段 3）——
	// 列表类只读（ro:true），save/delete 与显式重建都是写操作（不登记 ro）。
	"providers_list":                  {h: (*Server).adminProviders, ro: true},
	"provider_save":                   {h: (*Server).adminProviders},
	"provider_delete":                 {h: (*Server).adminProviders},
	"model_definitions_list":          {h: (*Server).adminModelCenter, ro: true},
	"model_definitions_save":          {h: (*Server).adminModelCenter},
	"model_versions_list":             {h: (*Server).adminModelCenter, ro: true},
	"model_versions_save":             {h: (*Server).adminModelCenter},
	"upstream_models_list":            {h: (*Server).adminModelCenter, ro: true},
	"upstream_models_save":            {h: (*Server).adminModelCenter},
	"model_capability_snapshots_list": {h: (*Server).adminModelCenter, ro: true},
	"model_price_versions_list":       {h: (*Server).adminModelCenter, ro: true},
	"model_price_versions_save":       {h: (*Server).adminModelCenter},
	"model_bindings_list":             {h: (*Server).adminModelBindings, ro: true},
	"model_bindings_save":             {h: (*Server).adminModelBindings},
	"model_bindings_delete":           {h: (*Server).adminModelBindings},
	"accounts_bindings_list":          {h: (*Server).adminModelBindings, ro: true},
	"abilities_rebuild":               {h: (*Server).adminModelBindings},

	// —— 调度引擎 / 熔断 / 健康检查 / 调度审计 / 会话绑定（阶段 4）——
	// 只读查询登记 ro:true；配置保存与熔断手动恢复是写操作（POST + CSRF）。
	"dispatch_settings":         {h: (*Server).adminDispatch, ro: true},
	"dispatch_set":              {h: (*Server).adminDispatch},
	"dispatch_circuit_status":   {h: (*Server).adminDispatch, ro: true},
	"dispatch_circuit_reset":    {h: (*Server).adminDispatch},
	"dispatch_health_status":    {h: (*Server).adminDispatch, ro: true},
	"dispatch_audit_list":       {h: (*Server).adminDispatch, ro: true},
	"dispatch_session_bindings": {h: (*Server).adminDispatch, ro: true},
	"dispatch_logs":             {h: (*Server).adminDispatch, ro: true},

	// —— 上下文与思考诊断（阶段 5，只读）——
	"context_diag_detail": {h: (*Server).adminContext, ro: true},
	"context_diag_stats":  {h: (*Server).adminContext, ro: true},

	// —— 阶段 7 RBAC：角色与权限点管理（仅超管；adminrbac.go 内再判一次）——
	// 角色管理整组属「超管专属」（§3.1/§4.1：角色管理路由仅超管可调）：
	// 读写都标 admin:manage。admin:manage 授予普通角色即等同超管角色管理权，
	// 所以默认只有 super_admin（'*'）命中；只读 route 标 admin:read 会让
	// 「持 admin:manage 的管理员」反而看不了自己的角色管理界面，语义割裂。
	"admin_role_list":   {h: adminRBACHandler, ro: true, perm: "admin:manage"},
	"admin_perm_list":   {h: adminRBACHandler, ro: true, perm: "admin:manage"},
	"admin_admin_list":  {h: adminRBACHandler, ro: true, perm: "admin:manage"},
	"admin_role_create": {h: adminRBACHandler, perm: "admin:manage"},
	"admin_role_update": {h: adminRBACHandler, perm: "admin:manage"},
	"admin_role_delete": {h: adminRBACHandler, perm: "admin:manage"},
	"admin_role_assign": {h: adminRBACHandler, perm: "admin:manage"},

	// —— 阶段 7 风控 / 管理操作审计（只读；adminriskevents.go / adminauditops.go）——
	// perm 显式标 risk:read / audit:read（按 ro + 路由名前缀也能推导，但这里写明，
	// 便于角色管理界面一眼看出这些路由要哪个权限点）。
	// risk_events 与 audit_ops 是**只读**路由：风险事件的处置动作（自动禁用 Key）
	// 是系统按 settings 开关做的，不通过这两个接口。
	"risk_events":       {h: adminRiskEventsHandler, ro: true, perm: "risk:read"},
	"risk_event_detail": {h: adminRiskEventsHandler, ro: true, perm: "risk:read"},
	"audit_ops":         {h: adminAuditOpsHandler, ro: true, perm: "audit:read"},
	"audit_ops_detail":  {h: adminAuditOpsHandler, ro: true, perm: "audit:read"},

	// —— 阶段 8 告警（adminalerts.go）：列表/确认，规则读取/保存 ——
	"alerts_list":     {h: adminAlertsHandler, ro: true, perm: "risk:read"},
	"alert_ack":       {h: adminAlertsHandler, perm: "risk:write"},
	"alert_rules_get": {h: adminAlertsHandler, ro: true, perm: "risk:read"},
	"alert_rules_set": {h: adminAlertsHandler, perm: "risk:write"},

	// —— 阶段 8 诊断/统计（adminmetrics.go）：全部只读，用 audit:read ——
	"diagnose_errors": {h: adminMetricsHandler, ro: true, perm: "audit:read"},
	"token_diff":      {h: adminMetricsHandler, ro: true, perm: "audit:read"},
	"provider_stats":  {h: adminMetricsHandler, ro: true, perm: "audit:read"},
	"usage_stats":     {h: adminMetricsHandler, ro: true, perm: "audit:read"},
	// 仪表盘多维筛选（时间/用户/模型/供应商/账号）：只读
	"dashboard_metrics": {h: adminMetricsHandler, ro: true, perm: "audit:read"},
}

// init 把本分表合并进权威表 adminHandlers。
//
// 包级变量先于所有 init 完成初始化，所以这里 adminHandlers 一定已就绪；
// 两张分表各自合并，重名会由 registerAdminRoutes 直接 panic（fail fast）。
func init() {
	registerAdminRoutes(adminHandlersPart3)
}
