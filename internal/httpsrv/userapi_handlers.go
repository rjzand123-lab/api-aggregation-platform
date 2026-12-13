// 用户端 route → 处理器映射（**唯一权威登记**）。
//
// 重构由来（2026-11-30）：原来三个维度各自登记、靠人工同步——
//
//	① userRoutes（map[string]bool）      → 接口是否存在
//	② handleUserAPI 的 switch 字面量列表  → 怎么处理
//	③ userReadOnlyRoutes / publicUserRoutes → 方法收口 / 免登录
//
// 漏登 ② 不会编译报错，请求落到 default 返回 503
// 「接口尚未迁移到 Go 实现: xxx」——key_limit_update 就是这样坏的：
// 实现（userapi_keylimit.go）早就写好、①也登了，唯独 ② 漏了它，
// 用户点「保存密钥偏好」（每分钟上限/超长处置）必然失败。
//
// 现在三个维度合并进**一张表**：键 = 接口是否存在，值里的 h = 去处，
// ro = 是否只读（允许 GET），pub = 是否免登录。
// 少写 h 会被 init() 的启动期自检拦下，「存在但无处可去」
// 「放行了却不认识」这类漂移结构上不可能发生。
//
// 新增用户端接口 = 在这里加一行。没有第二处要登记。
// 处理器签名适配器与 requireWriteMethodRO 在同目录 userapi_handlerfns.go。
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

	// —— 会话 ——
	"logout": {h: userLogoutHandler},
	"csrf":   {h: userCSRFHandler, ro: true},
	"me":     {h: (*Server).userProfile, ro: true},
	// overview 是「首页概览」，纯只读查询
	"overview": {h: (*Server).userProfile, ro: true},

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

	// —— 模型与源 ——
	"models":       {h: (*Server).userSourcesList, ro: true},
	"sources":      {h: (*Server).userSourcesList, ro: true},
	"model_prices": {h: userModelPricesHandler, ro: true},

	// 请求日志与载荷：只能看自己密钥产生的记录（userlogs.go / userlogpayload.go）
	"logs":        {h: userLogsHandler, ro: true},
	"log_payload": {h: userLogPayloadHandler, ro: true},

	"source_save":   {h: (*Server).userSourceManage},
	"source_toggle": {h: (*Server).userSourceManage},
	"source_delete": {h: (*Server).userSourceManage},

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
	"source_test":         {h: (*Server).userSourceProbe},
	"source_speed_test":   {h: (*Server).userSourceProbe},
	"balance":             {h: (*Server).userSourceProbe, ro: true},

	// —— 钱包 / 签到 / 额度包 ——
	// 在线支付：两条都必须 POST（见 userpay.go / paynotify.go）。
	//
	// pay_status 虽然名字像查询，但它会**主动调平台查单并在确认到账后写库**
	//（标记 PAID + 入账）。因此不能标 ro：标了就等于允许 GET，而 GET 会绕过
	// CSRF 校验——等于给了「让已登录用户被动触发一次入账」的口子。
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
	"relay_device_reset":    {h: userRelayAccountHandler},
	"relay_device_clear":    {h: userRelayAccountHandler},
	"relay_device_get":      {h: userRelayAccountHandler, ro: true},

	// —— 反代渠道探测（trae / wb / relay 等上游能力）——
	"trae_probe":          {h: userRelayRouteHandler, ro: true},
	"trae_credits":        {h: userRelayRouteHandler, ro: true},
	"trae_checkin":        {h: userRelayRouteHandler},
	"trae_rates":          {h: userRelayRouteHandler, ro: true},
	"trae_cred_parse":     {h: userRelayRouteHandler, ro: true},
	"trae_models_import":  {h: userRelayRouteHandler},
	"relay_probe":         {h: userRelayRouteHandler, ro: true},
	"wb_protocols":        {h: userRelayRouteHandler, ro: true},
	"wb_fetch_models":     {h: userRelayRouteHandler, ro: true},
	"wb_credits":          {h: userRelayRouteHandler, ro: true},
	"wb_checkin":          {h: userRelayRouteHandler},
	"trae_login_start":    {h: userRelayRouteHandler},
	"trae_login_poll":     {h: userRelayRouteHandler},
	"trae_login_complete": {h: userRelayRouteHandler},
	"wb_login_start":      {h: userRelayRouteHandler},
	"wb_login_poll":       {h: userRelayRouteHandler},
	"wb_probe_effort":     {h: userRelayRouteHandler},
}

// init 启动期自检：登记了却没有处理器的路由直接让进程起不来。
//
// 为什么用 panic 而不是打日志：h 为 nil 只可能是编码错误（编译能过、
// 逻辑错），静默放行等于把「接口存在但永远 500」带到线上。
// fail fast 让错误在部署那一刻暴露，而不是等用户点保存才发现。
//
// 注意：**不要**在表里留 nil 占位——那不是占位，是启动失败。
func init() {
	for route, e := range userHandlers {
		if e.h == nil {
			panic("userHandlers: route " + route + " 没有处理器（登记了却没有去处）")
		}
	}
}
