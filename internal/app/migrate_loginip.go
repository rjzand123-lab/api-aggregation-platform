// 登录 IP 与请求 IP 的增量迁移（2026-12-11）。
//
// 两个需求合并在这一个文件里，因为它们是同一条链路的两端：
//
//	登录 IP    —— 「这个人从哪儿登进后台/用户中心」，防异地盗号；
//	请求 IP    —— 「这个人的 API 调用从哪儿来」，防换 IP 绕过限速。
//
// ## 为什么请求 IP 要三列
//
// 只存一个「最终认定 IP」时，日志里看不出「他是套了代理」还是「他真的
// 从那个 IP 来」。三列并排就能一眼分辨（详见 app/clientip_info.go）：
//
//	client_ip            最终认定 IP（限速键用的就是它）
//	client_ip_direct     直连来源地址（生产是 frpc/nginx 的地址）
//	client_ip_forwarded  代理头原始声明（X-Forwarded-For / CF-Connecting-IP）
//
// 三列全部允许为空串默认值：老数据与新库的默认形态一致，
// 不会出现「历史行是 NULL、新行是空串」两种空值语义。
//
// ## 为什么登录 IP 要两列
//
// 只记「本次登录 IP」时，用户看不到「这次和上次是不是同一个地方」，
// 而异地登录恰恰只有对比才有意义。所以登录成功时把旧的 last_login_ip
// 挪到 prev_login_ip，再写新的（见 app/loginip.go）。
package app

// schemaMigrationsLoginIP 登录 IP 与请求 IP 的列清单
//
// 由 init 追加到 schemaMigrationsCore 末尾（与 migrate_keyprefs.go 同一范式），
// 由 migrate_part3.go 的 RunMigrations 统一执行，幂等（先查 information_schema）。
var schemaMigrationsLoginIP = []schemaColumn{
	{
		Table: "users", Column: "last_login_ip",
		DDL: "varchar(45) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '本次登录来源 IP（varchar(45) 容得下 IPv6）'",
		Why: "用户概览页与管理端用户列表要显示「最近一次从哪儿登录」；缺列时登录照常成功但看不到任何登录来源",
	},
	{
		Table: "users", Column: "prev_login_ip",
		DDL: "varchar(45) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '上一次登录来源 IP（用于与本次对比，发现异地登录）'",
		Why: "只有本次 IP 时无法判断「是不是换了地方」，异地登录提示依赖两列对比",
	},
	{
		Table: "users", Column: "last_login_at",
		DDL: "datetime DEFAULT NULL COMMENT '最近一次登录成功时间'",
		Why: "登录 IP 没有时间就没有判读价值（分不清是三年前的还是刚才的）",
	},
	{
		Table: "request_logs", Column: "client_ip",
		DDL: "varchar(45) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '最终认定的客户端 IP（限速键同源）'",
		Why: "请求日志要能回答「这次调用从哪儿来」，也是核对限速键的唯一依据",
	},
	{
		Table: "request_logs", Column: "client_ip_direct",
		DDL: "varchar(45) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '直连来源地址（frpc/nginx 的地址）'",
		Why: "与最终 IP 对比可看出链路形态；缺列时无法判断 IP 是直连还是透传得来",
	},
	{
		Table: "request_logs", Column: "client_ip_forwarded",
		DDL: "varchar(255) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '代理头原始声明（X-Forwarded-For / CF-Connecting-IP，截断保存）'",
		Why: "客户端自带 X-Forwarded-For 是换 IP 绕过限速的典型特征；不存原文就无法事后识别",
	},
}

func init() {
	schemaMigrationsCore = append(schemaMigrationsCore, schemaMigrationsLoginIP...)
}
