// 本文件由 migrate.go 按职责拆分而来（原文件超 200 行目标线）。
//
// 只放 sys 数据：schemaMigrationsCore 的条目清单。机制（版本标记 / 指纹 /
// 执行与失败处理）在 migrate.go 与 migrate_part3.go；其它专项清单
// （keyprefs / grantkind / products / tierplans …）各自在同名文件里由
// init 追加到本切片。
package app

// schemaMigrations 全部增量迁移项（顺序执行，幂等）
//
// 2026-11-23 新增：
//   - api_sources.quota_reset_hour       上游每日额度的刷新整点（默认 0 点）
//   - api_sources.quota_reset_keywords   判定「额度耗尽」的响应体关键词
//   - api_sources.quota_exhausted_until  额度耗尽冷却到期时间（Redis 为主要载体，库里留痕）
//   - redeem_codes.grant_expire_days     该批次卡密的赠送金额有效天数（0 = 永不过期）
//   - user_grant_batches                 赠送额度按批次分别记账（金额加权过期）
var schemaMigrationsCore = []schemaColumn{
	{
		Table: "api_sources", Column: "quota_reset_hour",
		DDL: "tinyint(4) NOT NULL DEFAULT '0' COMMENT '上游每日额度刷新整点(0-23)，额度耗尽后冷却到该时刻'",
		Why: "每日额度耗尽后的冷却目标时刻",
	},
	{
		Table: "api_sources", Column: "quota_reset_keywords",
		DDL: "varchar(500) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '判定额度耗尽的响应体关键词(逗号分隔)'",
		Why: "每日额度耗尽的识别口径（可按源配置）",
	},
	{
		Table: "api_sources", Column: "quota_exhausted_until",
		DDL: "datetime DEFAULT NULL COMMENT '额度耗尽冷却到期时间(与Redis key同步，便于后台展示)'",
		Why: "额度耗尽状态的库内留痕",
	},
	{
		Table: "api_sources", Column: "quota_exhausted_codes",
		DDL: "varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '判定额度耗尽的状态码(逗号分隔，默认402)'",
		Why: "每日额度耗尽的识别口径（状态码维度）",
	},
	{
		Table: "api_sources", Column: "session_affinity",
		DDL: "tinyint(4) NOT NULL DEFAULT '-1' COMMENT '会话粘性：-1跟随全局 0关 1开（同一对话固定用同一密钥，降低风控）'",
		Why: "会话粘性开关（第14条）",
	},
	{
		Table: "api_sources", Column: "key_exclusive",
		DDL: "tinyint(4) NOT NULL DEFAULT '-1' COMMENT '密钥独占：-1跟随全局 0关 1开（密钥被占用时其它请求跳过它）'",
		Why: "密钥独占开关（第14条）",
	},
	{
		Table: "api_sources", Column: "key_cooldown_sec",
		DDL: "int(10) unsigned NOT NULL DEFAULT '0' COMMENT '密钥限流冷却秒数：0跟随全局(key_cooldown_sec，默认60)'",
		Why: "密钥冷却时长可按源单独设置",
	},
	{
		Table: "api_sources", Column: "quota_cooldown_sec",
		DDL: "int(10) unsigned NOT NULL DEFAULT '0' COMMENT '额度耗尽冷却秒数：0跟随全局(quota_cooldown_sec，默认86400)'",
		Why: "额度冷却时长可按源单独设置",
	},
	{
		Table: "api_sources", Column: "credit_cooldown_sec",
		DDL: "int(10) unsigned NOT NULL DEFAULT '0' COMMENT '反代积分用完冷却秒数：0跟随全局(credit_cooldown_sec，默认86400)'",
		Why: "积分用完冷却时长可按源单独设置",
	},
	{
		Table: "api_sources", Column: "quota_cooldown_follow_reset",
		DDL: "tinyint(4) NOT NULL DEFAULT '0' COMMENT '额度冷却是否锁到刷新整点：0用固定时长 1锁到刷新整点'",
		Why: "每日额度到点重置的渠道需要锁到整点而非固定24小时",
	},
	{
		Table: "redeem_codes", Column: "grant_expire_days",
		DDL: "int(10) unsigned NOT NULL DEFAULT '7' COMMENT '赠送金额有效天数(kind=1时生效，0=永不过期)'",
		Why: "卡密赠送金额的过期天数",
	},
	{
		Table: "relay_account_state", Column: "credits_packages",
		DDL: "text COLLATE utf8mb4_unicode_ci COMMENT '套餐明细JSON（WorkBuddy 等按套餐记账的渠道）'",
		Why: "弹窗「查积分」要显示各套餐名称/剩余/到期，只有合计数字时看不出套餐",
	},
	// 签到连续失败次数（2026-11-27 追加）。
	//
	// 为什么需要它：签到失败后的重试间隔要从「固定 30 分钟」改成
	// 「指数退避（30s 起，30min 封顶）」，而退避步长取决于**已经连败几次**。
	// 没有这个计数就只能一律等 30 分钟，于是上游 9074「没抢到名额」这种
	// 几分钟就能恢复的情况也要白等半小时——这正是站内多个账号
	// 一天下来只有少数几个签到的直接原因（官方 dsh-connect-trae 用
	// 30s→60s→…→30min 的退避，所以它能签满）。
	//
	// 语义：连续失败计数，签到成功或判定「今天已签」时清零。
	{
		Table: "relay_account_state", Column: "checkin_failures",
		DDL: "int(10) unsigned NOT NULL DEFAULT '0' COMMENT '签到连续失败次数（决定指数退避步长，成功即清零）'",
		Why: "签到重试要按连败次数做指数退避，固定 30 分钟会错过上游早放开的窗口",
	},
	// usage_daily_model 的 token 三列（2026-11-24 追加）。
	//
	// 老库升级路径：建表语句带上了这三列，但已存在的表不会因
	// CREATE TABLE IF NOT EXISTS 而变更结构，因此必须在这里补加。
	// 历史数据由 UsageDailyBackfill 回填（见 usagedaily.go）。
	{
		Table: "usage_daily_model", Column: "prompt_tokens",
		DDL: "bigint(20) NOT NULL DEFAULT '0' COMMENT '输入token合计(仅成功请求)'",
		Why: "趋势图悬停要按「用户×模型」展示 token 量，只有次数 n 不够",
	},
	{
		Table: "usage_daily_model", Column: "completion_tokens",
		DDL: "bigint(20) NOT NULL DEFAULT '0' COMMENT '输出token合计(仅成功请求)'",
		Why: "趋势图悬停要按「用户×模型」展示 token 量",
	},
	{
		Table: "usage_daily_model", Column: "cached_tokens",
		DDL: "bigint(20) NOT NULL DEFAULT '0' COMMENT '缓存命中token合计(仅成功请求)'",
		Why: "趋势图悬停要按「用户×模型」展示 token 量，命中部分单列",
	},

	// 2026-11-25：请求日志增加「错误来源」列。
	//
	// 需求：管理员看日志时无法区分 502/429 到底是**平台返回的**还是
	// **上游返回透传的**。两者排查方向完全相反：
	//   upstream —— 上游限流/故障，要换源或等上游恢复
	//   platform —— 我们自己拒绝（冷却/无源/参数校验），要调配置或代码
	//   network  —— 连接失败/客户端断开，没有 HTTP 响应（502 的常见来源）
	//
	// 取值：upstream / platform / network / 空（无错误或未判定）。
	// 用 varchar 而非 enum：后续新增分类不必再改表结构。
	{
		Table: "request_logs", Column: "error_source",
		DDL: "varchar(16) COLLATE utf8mb4_unicode_ci DEFAULT NULL COMMENT '错误来源：upstream上游/ platform本站/ network网络或客户端断开/ NULL未判定'",
		Why: "区分 502/429 是上游返回还是本站产生，否则排查方向会反",
	},
	{
		Table: "request_logs", Column: "is_admin_test",
		DDL: "tinyint(4) NOT NULL DEFAULT '0' COMMENT '1=管理端单行可用性测试（不属于任何客户端密钥、不扣用户钱包）'",
		Why: "日志页要能分辨「管理员点的测试」与「用户真实调用」，且月度对账不得把测试算进营收",
	},

	// 2026-11-26：用户可创建的反代渠道**白名单**。
	//
	// 需求：「授权的时候多选框选择让用户使用的反代渠道」。
	// users.relay_enabled 只能表达「开/关」，无法表达「只给他 Trae，不给 WorkBuddy」——
	// 而各反代渠道的上游账号成本、风控强度、可用性差别很大，必须能逐个授予。
	//
	// 存储：逗号分隔的协议 id（trae/workbuddy/kiro/qwen-code/iflow/gemini-cli）。
	// 用 varchar 而不是 SET/JSON：
	//   - SET 改协议要 ALTER TABLE，而协议表在代码里随时可能增删；
	//   - JSON 在 MySQL 5.7 上可用但本项目的 mydb 层统一按字符串读，多一层解析无收益。
	// 空串语义：**没有授权任何渠道**（比「全部授权」安全，符合最小权限原则）。
	{
		Table: "users", Column: "relay_protocols",
		DDL: "varchar(255) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '允许创建的反代协议白名单(逗号分隔，空=未授权任何渠道)'",
		Why: "relay_enabled 只能表达开关，无法逐个渠道授权；各反代渠道成本与风控差异大，需精确授予",
	},

	// 2026-11-27：等级压缩为四级后，「特权」不再占等级位，改为独立标记。
	//
	// 背景：原五级体系里 level=4「特权」是反代权限的唯一门槛，而 level=3
	// 「赞助」只影响折扣、无任何独立权限（空档）。压缩为四级后
	// （初级/中级/高级/最高），需要另找地方承载「贡献者」这个身份。
	//
	// 为什么用独立列而不是继续占等级位：贡献者身份与「能用多少档位」
	// 是正交的两件事——一个初级用户贡献上游后仍然是初级（调用自己的
	// 账号按 ×0.1 计费），只是多了贡献者权益。把它塞进等级会让
	// 「等级越高越便宜」的折扣逻辑失效（贡献者被误判成顶格用户）。
	//
	// 默认 0：历史数据无需迁移，所有存量用户都不是贡献者。
	{
		Table: "users", Column: "is_contributor",
		DDL: "tinyint(4) NOT NULL DEFAULT '0' COMMENT '1=贡献者（贡献了上游渠道，享自有账号免费调用等权益），与等级正交'",
		Why: "等级压缩为四级后「特权」不再占等级位，贡献者身份需要独立承载；混入等级会让折扣与权限判定互相污染",
	},

	// 2026-12-25：反代旧会话接续开关（三态：-1 跟随协议默认 / 0 关 / 1 开）。
	{
		Table: "api_sources", Column: "relay_session_continue",
		DDL: "tinyint(4) NOT NULL DEFAULT '-1' COMMENT '反代旧会话接续：-1=跟随协议默认 0=关 1=开'",
		Why: "是否接续反代上游的旧会话由渠道自行决定，三态默认跟随协议保持存量行为不变",
	},
}
