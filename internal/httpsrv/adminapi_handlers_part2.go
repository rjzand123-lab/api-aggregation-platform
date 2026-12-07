// 管理端路由表（续）：日志 / 资金 / 价格 / 卡密 / 源 / 源测试 / 源密钥 / 模型 / 反代。
//
// 从 adminapi_handlers.go 按体积拆出（原文件 262 行，超 240 死线）。
// Go 不允许把一个 map 字面量拆到两个文件，因此这里用「分部 + init 合并」：
// 每张分表在自己的文件里定义、在自己的 init() 里合并进 adminHandlers，
// 合并时做重名检测（重名 = 两条登记抢同一 route）。
//
// 本表之后的反代厂商 / 设置扩展 / 商品 / 贡献 / 用户绑定 / 代理 / 基础设置
// 在 adminapi_handlers_part3.go。新增接口时按业务域挑一张表加一行即可，
// 「新增接口只加一行」的性质不因拆表而改变。
package httpsrv

var adminHandlersPart2 = map[string]adminRoute{
	// —— 日志 ——
	"logs": {h: (*Server).adminLogs, ro: true},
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
	"logs_purge":  {h: (*Server).adminLogs},
	"log_payload": {h: (*Server).adminLogs, ro: true},

	// —— 资金 ——
	"balance_adjust":  {h: (*Server).adminBilling},
	"balance_logs":    {h: (*Server).adminBilling, ro: true},
	"key_quotas":      {h: (*Server).adminBilling, ro: true},
	"key_quota_set":   {h: (*Server).adminBilling},
	"balance_convert": {h: (*Server).adminBilling},
	// 资金账本：纯只读（前端 admin-user-billing-audit.js 用 GET）
	"audit_logs": {h: adminAuditLogsHandler, ro: true},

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

	// —— 模型 ——
	"models":       {h: (*Server).adminModels, ro: true},
	"model_save":   {h: (*Server).adminModels},
	"model_toggle": {h: (*Server).adminModels},

	// —— 反代账号 ——
	"relay_checkin_save":     {h: (*Server).adminRelayAccount},
	"relay_checkin_all":      {h: (*Server).adminRelayAccount},
	"relay_credits_refresh":  {h: (*Server).adminRelayAccount},
	"relay_device_reset":     {h: (*Server).adminRelayAccount},
	"relay_device_clear":     {h: (*Server).adminRelayAccount},
	"relay_device_get":       {h: (*Server).adminRelayAccount},
	"relay_credits_settings": {h: (*Server).adminRelayAccount, ro: true},
	"relay_checkin_settings": {h: (*Server).adminRelayAccount, ro: true},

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
	"wb_login_start":      {h: (*Server).adminRelay},
	"wb_login_poll":       {h: (*Server).adminRelay},
	"wb_probe_effort":     {h: (*Server).adminRelay, ro: true},
	"trae_probe":          {h: (*Server).adminRelay, ro: true},
	"trae_credits":        {h: (*Server).adminRelay, ro: true},
	"trae_checkin":        {h: (*Server).adminRelay},
	"trae_rates":          {h: (*Server).adminRelay, ro: true},
	"trae_test_account":   {h: (*Server).adminRelay},
	"trae_login_start":    {h: (*Server).adminRelay},
	"trae_login_poll":     {h: (*Server).adminRelay},
	"trae_login_complete": {h: (*Server).adminRelay},
}

// init 把本分表合并进权威表 adminHandlers。
//
// 放在定义表的同一个文件里是刻意的：2026-11-30 拆表时合并点写在了主文件
// （adminapi_handlers.go），却漏掉这段代码，结果本表 123 条路由全部没登记，
// 管理后台每个页面都回 404「未知接口」。谁定义表谁负责注册，新增分表照抄
// 这一行即可，不依赖主文件记得它的存在。
//
// 包级变量先于所有 init 完成初始化，所以这里 adminHandlers 一定已就绪。
func init() {
	registerAdminRoutes(adminHandlersPart2)
}
