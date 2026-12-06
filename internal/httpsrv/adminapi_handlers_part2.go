// 管理端路由表（续）：日志 / 资金 / 价格 / 卡密 / 源 / 模型 / 反代 / 设置。
//
// 从 adminapi_handlers.go 按体积拆出（原文件 262 行，超 240 死线）。
// Go 不允许把一个 map 字面量拆到两个文件，因此这里用「分部 + init 合并」：
// 本文件的表叫 adminHandlersPart2，由 adminapi_handlers.go 的 init()
// 合并进 adminHandlers，合并时做重名检测（重名 = 两条登记抢同一 route）。
package httpsrv

// adminHandlersPart2 管理端路由表第二部分
var adminHandlersPart2 = map[string]adminRoute{
	// —— 日志 ——
	"logs": {h: (*Server).adminLogs, ro: true},
	// 订单列表（2026-12-05）：只读 pay_orders，不写库、不打平台。
	// 手动「同步查单」是另一条路由——列表页刷新不该有副作用。
	"pay_orders": {h: adminPayOrdersHandler, ro: true},
	// 订单清理（2026-12-06）：未支付/未知状态可清，**PAID 永不删**。
	// preview=1 只返回统计不删行；all=1 清空全部未支付。见 adminpayorders_purge.go。
	"pay_orders_purge": {h: adminPayOrdersPurgeHandler},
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

	// —— 反代厂商 ——
	"qoder_pat_login":       {h: (*Server).adminRelayProviders},
	"qoder_probe":           {h: (*Server).adminRelayProviders, ro: true},
	"qoder_credits":         {h: (*Server).adminRelayProviders, ro: true},
	"qoder_checkin":         {h: (*Server).adminRelayProviders},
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
	"rpm_settings":           {h: (*Server).adminSettingsExt, ro: true},
	"rpm_set":                {h: (*Server).adminSettingsExt},
	"quality_settings":       {h: (*Server).adminSettingsExt, ro: true},
	"quality_set":            {h: (*Server).adminSettingsExt},
	"payload_settings":       {h: (*Server).adminSettingsExt, ro: true},
	"payload_set":            {h: (*Server).adminSettingsExt},
	"cdn_settings":           {h: (*Server).adminSettingsExt, ro: true},
	"cdn_set":                {h: (*Server).adminSettingsExt},
	"debug_clear_log":        {h: (*Server).adminSettingsExt},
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
