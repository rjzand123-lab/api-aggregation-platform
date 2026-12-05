// 档位月卡表建表语句（user_tier_plans，2026-12-05）。
//
// ## 为什么必须是独立表，不能复用 user_extra_grant_batches
//
// 档位月卡与额度包（Token Plan）是**两条互斥的商业通道**：
//
//	档位月卡  只决定「能不能调高档源、要不要付跨档加价」，不带任何 token 量
//	额度包    只决定「这次从包里扣多少 token」，不动余额
//
// 若把档位月卡做成一份 `token_limit=0` 的额度包，会踩这个致命坑：
// `Grant.Exhausted()` 对 `TokenLimit<=0` 永远返回 false（见 usergrant/grant.go），
// 于是这份包永远 active → `HasUsableTokenPlan` 恒真 →
// `PickBillingChannel` 永远返回 TokenPlan 通道 → **用户永远不扣余额**。
// 等于花一份月卡的钱买到永久免费额度，这是会直接亏穿的口子。
//
// ## 为什么自带 expire_at 就够「到期自动降级」
//
// 档位是**每次请求实时算**的（auth_part2.go 的 buildClient），不是写进
// users.level 的静态值。所以只要本表这一行过期，`TierPlanMask` 返回 0，
// 基准档位当场回落到密钥自身勾选的档位——不需要任何降级任务、不需要
// 改库、不存在「卡在中间」的状态。这也是它比 `users.level` 更适合
// 承载档位包的根本原因（level 是标量，没有到期时间）。
package app

import "strings"

// schemaMigrationTierPlanTables 档位月卡建表语句
var schemaMigrationTierPlanTables = []string{
	strings.Join([]string{
		"CREATE TABLE IF NOT EXISTS `user_tier_plans` (",
		"  `id` int(10) unsigned NOT NULL AUTO_INCREMENT,",
		"  `user_id` int(10) unsigned NOT NULL COMMENT 'users.id',",
		"  `tier_mask` tinyint(4) unsigned NOT NULL DEFAULT '0' COMMENT '本张月卡开放的档位掩码：初级1 中级2 高级4 最高8',",
		"  `expire_at` datetime DEFAULT NULL COMMENT '到期时间(NULL=永不过期)；过期后档位当场回落，无需降级任务',",
		"  `enabled` tinyint(4) NOT NULL DEFAULT '1' COMMENT '总开关：0=停用(立即失效) 1=启用',",
		"  `order_no` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '来源订单号(对账用；空=管理员手工发放)',",
		"  `remark` varchar(200) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '备注',",
		"  `created_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,",
		"  `updated_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,",
		"  PRIMARY KEY (`id`),",
		"  KEY `idx_user` (`user_id`),",
		"  KEY `idx_user_expire` (`user_id`, `expire_at`)",
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='档位月卡(只授予档位，不带 token 量；与额度包是两条独立通道)'",
	}, "\n"),
}
