// 管理端路由表（续二）：反代厂商 / 设置扩展 / 商品 / 贡献与评级 / 用户绑定 /
// 复读熔断 / 代理 / 反代列表 / 基础设置。
//
// 与 adminapi_handlers_part2.go 同属「分表」：本文件自己定义表、自己 init 合并。
// 为什么合并点必须跟着表走——2026-11-30 拆表时把合并写在了主文件
// （adminapi_handlers.go），却漏掉那段代码，结果 part2 的 123 条路由全部没
// 登记，管理后台每个页面都回 404「未知接口」。谁定义表谁负责注册。
//
// 新增接口仍然只加一行（挑业务域最贴近的那张表），没有第二处要登记。
package httpsrv

// adminHandlersPart3 管理端路由表第三部分
var adminHandlersPart3 = map[string]adminRoute{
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
	"rpm_settings":     {h: (*Server).adminSettingsExt, ro: true},
	"rpm_set":          {h: (*Server).adminSettingsExt},
	"quality_settings": {h: (*Server).adminSettingsExt, ro: true},
	"quality_set":      {h: (*Server).adminSettingsExt},
	"payload_settings": {h: (*Server).adminSettingsExt, ro: true},
	"payload_set":      {h: (*Server).adminSettingsExt},
	"cdn_settings":     {h: (*Server).adminSettingsExt, ro: true},
	"cdn_set":          {h: (*Server).adminSettingsExt},
	"debug_clear_log":  {h: (*Server).adminSettingsExt},
	// 前端 JS 报错落盘（2026-12-08）：调试浮层里的「前端 JS 报错」刷新即丢，
	// 这条路由让它进 debug.log，刷新/换页/换设备后仍能查。见 debuglog_client.go。
	"debug_report":           {h: adminDebugReportHandler},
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
	"tickets":      {h: adminTicketsHandler, ro: true},
	"ticket_get":   {h: adminTicketsHandler, ro: true},
	"ticket_reply": {h: adminTicketsHandler},
	"ticket_close": {h: adminTicketsHandler},
	"ticket_unban": {h: adminTicketsHandler},
	"ticket_complete": {h: adminTicketsHandler},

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
	// —— 界面显示（字号档位）——
	// 读写拆在 adminsettings-ui.go；实际生效的 --fs-* 变量由 /ui-scale.css
	// 动态输出（ui-scale.go），本对路由只动 settings.ui_font_scale 一行。
	// —— 本地用户系统（对齐 88 认证平台接口）——
	"user_auth_settings":    {h: (*Server).adminSettingsUserAuth, ro: true},
	"user_auth_set":         {h: (*Server).adminSettingsUserAuth},
	"user_auth_keys":        {h: (*Server).adminSettingsUserAuth, ro: true},
	"user_auth_key_create":  {h: (*Server).adminSettingsUserAuth},
	"user_auth_key_rotate":  {h: (*Server).adminSettingsUserAuth},
	"user_auth_key_revoke":  {h: (*Server).adminSettingsUserAuth},
	"ui_display_settings": {h: (*Server).adminSettingsUIDisplaySettings, ro: true},
	"ui_display_set":      {h: (*Server).adminSettingsUIDisplaySet},
}

// init 把本分表合并进权威表 adminHandlers。
//
// 包级变量先于所有 init 完成初始化，所以这里 adminHandlers 一定已就绪；
// 两张分表各自合并，重名会由 registerAdminRoutes 直接 panic（fail fast）。
func init() {
	registerAdminRoutes(adminHandlersPart3)
}