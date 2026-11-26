// 贡献者体系的表结构迁移（2026-11-27）。
//
// 需求概要：
//
//	用户贡献自己的上游渠道（免费/限量渠道，不接受按量付费），
//	获得两种回报之一：
//	  A. 自己调用该渠道免费（按平台价 ×0.1 收平台服务费），外加少量额度包
//	  B. 直接获得大量额度包
//	贡献者调用自己贡献的账号时，不扣额度包 token，只收平台服务费。
//
// 三张表各司其职：
//
//	source_key_owners     上游密钥的归属（谁能免费用这把密钥）
//	contrib_submissions   用户提交的贡献申请（含待审核的加密密钥）
//	source_rating         源的 S/A/B/C/D 评级（决定额度包档位）
//
// 为什么密钥归属要单独一张表而不是给 source_keys 加一列：
//
//	① source_keys 是**上游密钥**表，一把密钥可能被多个人贡献/认领，
//	   加 user_id 列只能表达「一个归属」，将来多人共享就要改表结构；
//	② 归属是有**生命周期**的（贡献者账号失效/积分耗尽即解除），
//	   单独成表可以带状态与失效时间，而 source_keys 的列语义应是静态属性；
//	③ 计费链路每笔请求都要查归属，单独表可加独立索引，
//	   不必动 source_keys 这个高频读的表结构。
package app

// schemaMigrationContribTables 贡献者体系建表清单
var schemaMigrationContribTables = []string{
	// source_key_owners：上游密钥 → 贡献者归属
	//
	// 计费时按「本次实际使用的 source_key_id」查本表：
	//   status=1 且 owner_user_id = 当前用户 → 收平台服务费（×0.1），不扣额度包
	//   其它 → 正常计费
	//
	// 为什么 key 是 (source_id, source_key_id) 而不是只 source_key_id：
	// source_keys.id 是全局主键，理论上唯一即可。但保留 source_id 是为了
	// 支持「按源查询本源下有哪些贡献者密钥」这类运营查询，且与
	// relay_account_state 的 (source_id, account_key) 风格一致。
	`CREATE TABLE IF NOT EXISTS ` + "`source_key_owners`" + ` (
  ` + "`id`" + ` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  ` + "`source_id`" + ` int(10) unsigned NOT NULL COMMENT 'api_sources.id',
  ` + "`source_key_id`" + ` int(10) unsigned NOT NULL COMMENT 'source_keys.id',
  ` + "`owner_user_id`" + ` int(10) unsigned NOT NULL COMMENT '贡献者 users.id',
  ` + "`reward_plan`" + ` tinyint(4) NOT NULL DEFAULT '0' COMMENT '回报方案：0=A(免费调用+小额包) 1=B(大额包)',
  ` + "`status`" + ` tinyint(4) NOT NULL DEFAULT '1' COMMENT '1=生效 0=已解除(上游失效/积分耗尽)',
  ` + "`revoked_at`" + ` datetime DEFAULT NULL COMMENT '解除时间',
  ` + "`revoke_reason`" + ` varchar(120) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '解除原因',
  ` + "`created_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  ` + "`updated_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (` + "`id`" + `),
  UNIQUE KEY ` + "`uk_source_key`" + ` (` + "`source_key_id`" + `),
  KEY ` + "`idx_owner`" + ` (` + "`owner_user_id`" + `,` + "`status`" + `),
  KEY ` + "`idx_source`" + ` (` + "`source_id`" + `,` + "`status`" + `)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='上游密钥的贡献者归属(计费时判定免费调用)'`,

	// contrib_submissions：贡献申请（含待审核的密钥密文）
	//
	// 安全要点：key_value_enc 存的是 AES-256-GCM 密文，与 source_keys
	// 同一套加密。管理端界面**只显示掩码**（如 sk-***abc），不显示明文。
	//
	// 「管理员看不到明文」能做到，「程序不能解密」做不到——审核通过后
	// 要自动建源，程序必须能解密。这是本设计的已知边界，已在界面文案说明。
	//
	// status 流转：
	//   0 pending  → 待审核（用户已提交，密钥已加密入库）
	//   1 approved → 已通过（程序已解密并写入 source_keys + source_key_owners）
	//   2 rejected → 已拒绝（附原因）
	`CREATE TABLE IF NOT EXISTS ` + "`contrib_submissions`" + ` (
  ` + "`id`" + ` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  ` + "`user_id`" + ` int(10) unsigned NOT NULL COMMENT '提交人 users.id',
  ` + "`base_url`" + ` varchar(500) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '上游完整请求地址',
  ` + "`protocol`" + ` varchar(32) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT 'openai' COMMENT '上游协议',
  ` + "`key_mask`" + ` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '密钥掩码(仅展示用，如 sk-***abc)',
  ` + "`key_value_enc`" + ` text COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '密钥密文(AES-256-GCM)，审核通过后解密写入 source_keys',
  ` + "`match_source_id`" + ` int(10) unsigned DEFAULT NULL COMMENT '匹配到的已有源 id，NULL=新源需创建',
  ` + "`upstream_kind`" + ` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT 'free' COMMENT '上游类型：free=免费/限量(唯一可接受) paid=按量付费(拒绝)',
  ` + "`reward_plan`" + ` tinyint(4) NOT NULL DEFAULT '0' COMMENT '用户选择的回报方案：0=A 1=B',
  ` + "`status`" + ` tinyint(4) NOT NULL DEFAULT '0' COMMENT '0=待审核 1=已通过 2=已拒绝',
  ` + "`review_note`" + ` varchar(255) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '审核备注/拒绝原因',
  ` + "`reviewed_by`" + ` varchar(50) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '审核人',
  ` + "`reviewed_at`" + ` datetime DEFAULT NULL COMMENT '审核时间',
  ` + "`created_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (` + "`id`" + `),
  KEY ` + "`idx_status`" + ` (` + "`status`" + `,` + "`created_at`" + `),
  KEY ` + "`idx_user`" + ` (` + "`user_id`" + `),
  KEY ` + "`idx_match`" + ` (` + "`match_source_id`" + `)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='用户贡献上游的申请(待审核密钥密文)'`,

	// source_rating：源的 S/A/B/C/D 评级（决定贡献礼包档位）
	//
	// 需求：「需要新增字段，然后有那种 ABCD 去进行评级吧，SABCD，S 为最高，
	// D 为最低」「取决于他贡献的上游那一种，就是限流频率」——
	// 即评级由管理员按上游质量（速度快、限流松）人工判定，
	// 程序据此自动发对应档位的额度包。
	//
	// 为什么用独立的 rating 列（char）而不是数值：
	// 需求明确是 S/A/B/C/D 五个字母等级，字母排序直觉上 A<B<C<D 与实际
	// 高低相反，用数值会诱导误判。用 char(1) 存字母、在代码里映射数值，
	// 语义与展示都直观。
	`CREATE TABLE IF NOT EXISTS ` + "`source_rating`" + ` (
  ` + "`source_id`" + ` int(10) unsigned NOT NULL COMMENT 'api_sources.id',
  ` + "`rating`" + ` char(1) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT 'C' COMMENT 'S/A/B/C/D，S最高',
  ` + "`note`" + ` varchar(120) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '评级说明(如限流/速度)',
  ` + "`updated_by`" + ` varchar(50) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '',
  ` + "`updated_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (` + "`source_id`" + `)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='源的S/A/B/C/D评级(决定贡献礼包档位)'`,
}
