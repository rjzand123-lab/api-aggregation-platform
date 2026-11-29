// 用户端路由表（从 userapi.go 拆出）。
//
// 为什么单独一个文件：userapi.go 同时装着「路由登记表」「分发入口」
// 「凭据校验」三件事，2026-11-28 新增 log_payload 后越过 240 行死线。
// 按职责拆比压缩代码更合适——三张表是纯数据登记，和分发逻辑的修改
// 频率、审阅关注点完全不同（改表容易漏登，改分发容易漏 case）。
//
// ⚠ 新增用户端接口必须同时登三处，缺任何一处都会出问题：
//
//	① userRoutes          —— 漏登 → 404「未知接口」（接口写好了却调不到）
//	② userReadOnlyRoutes  —— 只读接口漏登 → GET 被 405「仅支持 POST」
//	③ userapi.go 的 handleUserAPI switch —— 漏登 → 200 但什么都不做（静默失败）
//
// 2026-11-27 踩过：新增 model_prices 时只登了 ②③，漏了 ①，
// 结果接口 404，排查时容易误判成「服务没重启 / 编译没生效」。
// ②③ 只管「方法是否允许」「怎么处理」，**不负责接口是否存在**。
package httpsrv

// userRoutes 用户端路由表（**接口是否存在**的总登记）
var userRoutes = map[string]bool{
	"logout": true, "csrf": true, "me": true, "overview": true,
	"keys": true, "key_create": true, "key_toggle": true, "key_ds_toggle": true, "key_compat_set": true,
	"key_rep_toggle": true, "key_prefer_toggle": true, "key_tiers_update": true, "key_delete": true,
	"key_limit_update": true,
	"models":           true, "sources": true,
	"source_save": true, "source_toggle": true, "source_delete": true,
	"source_fetch_models": true, "source_test": true, "source_speed_test": true, "balance": true,
	"wallet": true, "wallet_day": true, "wallet_redeem": true, "key_quota": true,
	"checkin_status": true, "checkin": true,
	// 我的额度包（只读）：用户自查「哪些档位是额度给的、还剩多少、何时到期」
	"grants": true, "contrib_submit": true, "contrib_list": true,
	// 反代渠道账号操作（2026-11-26）：用户可建自己的反代源后，需要签到/积分/
	// 设备指纹/探测这些能力。全部经 relaySourceForUser 校验「只能操作自己的源」，
	// 详见 internal/httpsrv/relay-owner.go。
	"relay_checkin_save": true, "relay_checkin_all": true, "relay_credits_refresh": true,
	"relay_device_reset": true, "relay_device_clear": true, "relay_device_get": true,
	"trae_probe": true, "trae_credits": true, "trae_checkin": true, "trae_rates": true,
	"trae_cred_parse": true, "trae_models_import": true, "relay_probe": true,
	"wb_protocols": true, "wb_fetch_models": true, "wb_credits": true, "wb_checkin": true,
	"trae_login_start": true, "trae_login_poll": true, "trae_login_complete": true,
	"wb_login_start": true, "wb_login_poll": true, "wb_probe_effort": true,
	// 用户文档：等级结算机制 + 错误码解释（登录后才可访问）
	"docs": true,
	// 模型价格（2026-11-27）：按登录用户等级算实际单价。
	"model_prices": true,
	// 请求日志（2026-11-28）：用户自查自己的请求落在哪个源/密钥上。
	// 隔离靠 client_keys.user_id，详见 userlogs.go 的安全边界说明。
	"logs": true,
	// 单条日志载荷（2026-11-28）：日志页「操作」列查看自己这次对话实际发了
	// 什么。归属校验在 userlogpayload.go 的 userOwnsLog——**绝不能**复用管理端
	// adminLogPayload，那个按 id 直查、零归属校验。
	"log_payload": true,
}

// userReadOnlyRoutes 用户端只读路由白名单（允许 GET/HEAD）。
//
// 与 adminReadOnlyRoutes 同一套收口思路：写路由必须 POST，
// 未登记的默认按写路由处理（更严格），避免 GET 绕过 CSRF。
var userReadOnlyRoutes = map[string]bool{
	"csrf": true, "me": true, "overview": true,
	"keys": true, "models": true, "sources": true, "balance": true,
	"wallet": true, "wallet_day": true, "checkin_status": true, "grants": true, "contrib_list": true,
	// 反代只读：探测/查积分/查协议（不写任何数据）
	"trae_probe": true, "trae_credits": true, "trae_rates": true, "trae_cred_parse": true,
	"relay_probe": true, "wb_protocols": true, "wb_fetch_models": true, "wb_credits": true,
	"relay_device_get": true,
	"docs":             true,
	// 模型价格：纯只读查询（前端 model-price.js 用 GET）
	"model_prices": true,
	// 请求日志：纯只读查询
	"logs":        true,
	"log_payload": true,
}

// publicUserRoutes 无需登录的路由
var publicUserRoutes = map[string]bool{
	"login": true, "register": true, "register_status": true,
}
