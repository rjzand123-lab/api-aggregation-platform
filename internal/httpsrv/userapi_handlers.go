// 用户端 route → 处理器映射（唯一权威登记）：键=接口存在，h=去处，ro=只读，pub=免登录。
// 新增用户端接口只在这里加一行；少写 h 会被 init 自检拦下。
package httpsrv

import "net/http"

// userRouteHandler 用户端统一处理器签名。
//
// 用 type alias（"="）而非 defined type：method expression
// （如 (*Server).userProfile，类型为 func(*Server, w, r, route, sess, user)）
// 可直接赋值，不必逐个套包装。签名对不上的少数几个在 userapi_handlerfns.go 适配。
type userRouteHandler = func(s *Server, w http.ResponseWriter, r *http.Request,
	route string, sess *session, user map[string]any)

// userRoute 一条用户端路由的完整登记
type userRoute struct {
	// h 处理器（必需）。nil 会被启动期自检拦下——登记了却没有去处。
	h userRouteHandler
	// ro 只读：允许 GET/HEAD。写路由必须 POST，杜绝 GET 绕过 CSRF。
	ro bool
	// pub 免登录：在鉴权之前分发（login / register / register_status）。
	pub bool
}

// userHandlers 用户端路由表
//
// 分组顺序与前端页面顺序一致，便于核对。零值字段可省略。
var userHandlers = map[string]userRoute{
	// —— 公开路由：无需登录（pub）——
	"login":           {h: userPublicHandler, pub: true},
	"register":        {h: userPublicHandler, pub: true},
	"register_status": {h: userPublicHandler, pub: true},
	"register_send":   {h: userPublicHandler, pub: true},
	// 找回密码：邮箱验证码分三步，全部匿名且只接受 POST
	"password_reset_send":    {h: userPublicHandler, pub: true},
	"password_reset_confirm": {h: userPublicHandler, pub: true},
	// 老账号首次登录补邮箱（迁移用，验证码通过前不建会话）
	"email_bind_send":   {h: userPublicHandler, pub: true},
	"email_bind_verify": {h: userPublicHandler, pub: true},

	// —— 会话 ——
	"logout": {h: userLogoutHandler},
	"csrf":   {h: userCSRFHandler, ro: true},
	"me":     {h: (*Server).userProfile, ro: true},
	// overview 是「首页概览」，纯只读查询
	"overview": {h: (*Server).userProfile, ro: true},

	// —— 个人中心：改昵称 / 绑定邮箱（预留验证）/ 修改密码 ——
	"profile_update":  {h: (*Server).userProfileHandler},
	"email_bind":      {h: (*Server).userProfileHandler},
	"password_change": {h: (*Server).userProfileHandler},
	// 登录日志（只读，只看自己）
	"login_logs": {h: userLoginLogsHandler, ro: true},

	// 用户文档：等级结算机制 + 错误码解释（登录后才可访问）
	"docs": {h: userDocsHandler, ro: true},

	// —— 密钥管理：全部经 userKeys 按 route 分支 ——
	// （userapi_part5.go / userapi_part5_part2.go / userapi_keylimit.go）
	"keys":              {h: (*Server).userKeys, ro: true},
	"key_create":        {h: (*Server).userKeys},
	"key_toggle":        {h: (*Server).userKeys},
	"key_ds_toggle":     {h: (*Server).userKeys},
	"key_compat_set":    {h: (*Server).userKeys},
	"key_rep_toggle":    {h: (*Server).userKeys},
	"key_prefer_toggle": {h: (*Server).userKeys},
	"key_tiers_update":  {h: (*Server).userKeys},
	"key_delete":        {h: (*Server).userKeys},
	"key_quota":         {h: (*Server).userKeys},
	// 每分钟上限 + 超长处置（偏好，非权限；用户可改但不得超等级默认）
	"key_limit_update": {h: (*Server).userKeys},
	// 阶段 7 T7.4：密钥访问控制（IP 白/黑名单、模型/源权限、并发/TPM）
	"key_access_get":    {h: (*Server).userKeys, ro: true},
	"key_access_update": {h: (*Server).userKeys},

	// —— 模型与源 ——
	"models":       {h: (*Server).userSourcesList, ro: true},
	"sources":      {h: (*Server).userSourcesList, ro: true},
	"model_prices": {h: userModelPricesHandler, ro: true},
	// 阶段 3：用户端只读模型绑定（仅本人名下渠道；不放开写操作）
	"user_model_bindings_list": {h: (*Server).userModelBindingsList, ro: true},

	// 请求日志：只能看自己密钥产生的记录（userlogs.go）；载荷仅管理端可见
	"logs": {h: userLogsHandler, ro: true},

	"source_save":   {h: (*Server).userSourceManage},
	"source_toggle": {h: (*Server).userSourceManage},
	"source_delete": {h: (*Server).userSourceManage},
	// 编辑弹窗取原始密钥（列表接口只给脱敏掩码；写路由必须 POST）
	"source_keys_reveal": {h: (*Server).userSourceManage},

	// 邀请中心：自己的邀请链接 + 邀请了多少人 + 累计返利（只读）
	"invite": {h: userInviteHandler, ro: true},

	// —— 工单与 API 暂停通知（2026-12-09）——
	// 内容安全命中后只停 API、不封账号：用户仍可登录并在工单里申诉。
	"tickets":           {h: userTicketsHandler, ro: true},
	"ticket_create":     {h: userTicketsHandler},
	"ticket_get":        {h: userTicketsHandler, ro: true},
	"ticket_reply":      {h: userTicketsHandler},
	"moderation_notice": {h: userTicketsHandler, ro: true},

	// 源探测：balance 只读；其余三条原本不在只读白名单，保持「必须 POST」，
	// 本次重构**不借机放宽方法收口**（GET 会绕过 CSRF 这一层）。
	"source_fetch_models": {h: (*Server).userSourceProbe},
	"alipay_catalog":      {h: userAlipayCatalogHandler},
	"source_test":         {h: (*Server).userSourceProbe},
	"source_speed_test":   {h: (*Server).userSourceProbe},
	"balance":             {h: (*Server).userSourceProbe, ro: true},

	// —— 钱包 / 签到 / 额度包 ——
	// pay_status 会主动查单并写库，不能标 ro（GET 绕过 CSRF 等于被动触发入账）。
	"pay_create": {h: userPayHandler},
	// 余额支付（2026-12-08）：用充值余额直接买额度包。
	//
	// 独立路由而不是 pay_create 的一个分支：那条路由的语义是「建单 → 去收银台」，
	// 而这条当场扣钱当场发货、没有收银台。混在一起前端只能靠响应形状猜成败。
	// 写钱，必须 POST。
	"pay_balance": {h: userPayBalanceHandler},
	"pay_status":  {h: userPayHandler},
	// 支付方式查询：只读（不写库、不打平台的下单接口，只问一次可用性），
	// 因此可以 GET。它不含任何凭据，前端拿来渲染收银台的支付方式选项。
	"pay_channels": {h: userPayChannelsHandler, ro: true},
	// 通知已读（2026-12-06）：定价变更弹窗「看过一次就不再弹」。
	// get 只读；seen 写 Redis，所以不标 ro。
	"user_notice_get":  {h: userNoticeGetHandler, ro: true},
	"user_notice_seen": {h: userNoticeSeenHandler},
	// 条款确认留痕（数据库，作证据用）：GET 查已确认版本 / POST 记一条
	// 条款确认留痕（数据库，作证据用，与上面的 Redis 通知标记分开）：
	// get 只读；ack 写库，不标 ro。
	"user_notice_ack_get": {h: userNoticeAckGetHandler, ro: true},
	"user_notice_ack":     {h: userNoticeAckHandler},
	// 站内公告（2026-12-06）：get 只读；ack 写 Redis 已读标记，不标 ro。
	"user_announcements": {h: userAnnouncementsHandler, ro: true},
	// 通知中心（铃铛）：历史全部公告，含已过期。只读。
	"user_announcement_history": {h: userAnnouncementHistoryHandler, ro: true},
	"user_announcement_ack":     {h: userAnnouncementAckHandler},
	// 可购买商品列表（只读，含 stock=0 的行供前端显示「已售罄」）
	"products_public": {h: userProductsHandler, ro: true},
	// 定价换算基准（只读）：plan-pricing.js 的峰谷价与命中率由后端下发，
	// 前端不再持有任何价格常量——写死过，改价时漂移了 15.4%。
	"plan_pricing": {h: userPlanPricingHandler, ro: true},

	// —— 我的订单 ——
	// 列表只读；续付是写（关旧单 + 归还库存 + 建新单），必须 POST 且不标 ro。
	"user_orders": {h: userOrdersHandler, ro: true},
	"pay_repay":   {h: userOrdersHandler},
	// 取消未支付订单：写（改状态 + 归还库存），必须 POST。
	// 只对 CREATED 生效——已支付的单要走退款，不是这条。
	"pay_cancel": {h: userPayCancelHandler},
	// 退款申请（2026-12-07）：list 只读；apply 写库（**不动钱**，只落申请单 +
	// 审计），所以必须 POST。审核在管理端（refund_list / refund_review）。
	"user_refunds":      {h: userRefundHandler, ro: true},
	"user_refund_apply": {h: userRefundHandler},

	"wallet":         {h: (*Server).userWallet, ro: true},
	"wallet_day":     {h: (*Server).userWallet, ro: true},
	"wallet_redeem":  {h: (*Server).userWallet},
	"checkin_status": {h: (*Server).userWallet, ro: true},
	"checkin":        {h: (*Server).userWallet},
	"grants":         {h: userGrantsHandler, ro: true},

	// —— 贡献上游 ——
	"contrib_submit": {h: userContribHandler},
	"contrib_list":   {h: userContribHandler, ro: true},

	// —— 反代渠道账号操作 ——
	// 归属校验：handler 内部用 relayCredential(r, uid) / relaySourceFor 按 uid 过滤，
	// 传别人的 source_id 只会拿到「渠道不存在或无权操作」（见 relay-owner.go）。
	"relay_checkin_save":    {h: userRelayAccountHandler},
	"relay_checkin_all":     {h: userRelayAccountHandler},
	"relay_credits_refresh": {h: userRelayAccountHandler},
	"relay_account_export":  {h: userRelayAccountHandler, ro: true},
	"relay_account_import":  {h: userRelayAccountHandler},
	"relay_device_reset":    {h: userRelayAccountHandler},
	"relay_device_clear":    {h: userRelayAccountHandler},
	"relay_device_get":      {h: userRelayAccountHandler, ro: true},

	// —— 反代渠道探测（trae / wb / relay 等上游能力）——
	"trae_probe":          {h: userRelayRouteHandler, ro: true},
	"trae_credits":        {h: userRelayRouteHandler, ro: true},
	"trae_checkin":        {h: userRelayRouteHandler},
	"trae_rates":          {h: userRelayRouteHandler, ro: true},
	"trae_draw_image":     {h: userRelayRouteHandler},
	"trae_cred_parse":     {h: userRelayRouteHandler, ro: true},
	"trae_models_import":  {h: userRelayRouteHandler},
	"relay_probe":         {h: userRelayRouteHandler, ro: true},
	"wb_protocols":        {h: userRelayRouteHandler, ro: true},
	"wb_fetch_models":     {h: userRelayRouteHandler, ro: true},
	"wb_credits":          {h: userRelayRouteHandler, ro: true},
	"wb_checkin":          {h: userRelayRouteHandler},
	"wb_benefits":         {h: userRelayRouteHandler, ro: true},
	"wb_benefit_claim":    {h: userRelayRouteHandler},
	"wb_draw_image":       {h: userRelayRouteHandler},
	"wb_video_submit":     {h: userRelayRouteHandler},
	"wb_video_poll":       {h: userRelayRouteHandler},
	"wb_web_search":       {h: userRelayRouteHandler, ro: true},
	"trae_login_start":    {h: userRelayRouteHandler},
	"trae_login_poll":     {h: userRelayRouteHandler},
	"trae_login_complete": {h: userRelayRouteHandler},
	"wb_login_start":      {h: userRelayRouteHandler},
	"wb_login_poll":       {h: userRelayRouteHandler},
	"wb_probe_effort":     {h: userRelayRouteHandler},
	"wb_model_tps":        {h: userRelayRouteHandler},
	"wb_model_probe":      {h: userRelayRouteHandler},
	"qoder_pat_login":     {h: userRelayRouteHandler},
	"qoder_oauth_begin":   {h: userRelayRouteHandler},
	"qoder_oauth_poll":    {h: userRelayRouteHandler, ro: true},
	"qoder_probe":         {h: userRelayRouteHandler, ro: true},
	"qoder_credits":       {h: userRelayRouteHandler, ro: true},
	"qoder_checkin":       {h: userRelayRouteHandler},
	"qoder_web_search":    {h: userRelayRouteHandler, ro: true},
	"qoder_image_search":  {h: userRelayRouteHandler, ro: true},
	"qoder_draw_image":    {h: userRelayRouteHandler},
	"qoder_video_submit":  {h: userRelayRouteHandler},
	"qoder_video_poll":    {h: userRelayRouteHandler, ro: true},

	"trae_test_account": {h: userRelayRouteHandler},
	// 账号行启停：只允许操作本人源下的账号（ownerUID 校验）
	"source_key_toggle": {h: userRelayRouteHandler},

	// —— 调试（2026-12-24）：用户端也能看到调试面板与上报错误 ——
	"debug_status": {h: userDebugStatusHandler, ro: true},
	"debug_logic":  {h: userDebugLogicHandler},
	"debug_report": {h: userDebugReportHandler},
}

// init 启动期自检：登记了却没有处理器的路由直接让进程起不来（fail fast，不留 nil 占位）。
func init() {
	for route, e := range userHandlers {
		if e.h == nil {
			panic("userHandlers: route " + route + " 没有处理器（登记了却没有去处）")
		}
	}
}
