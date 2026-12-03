// 商品表建表语句（products）。
//
// 本文件由 migrate_part3.go 的迁移入口合并执行（与其他
// schemaMigration*Tables 一起遍历，IF NOT EXISTS 幂等），写法照抄
// migrate_orders.go。
//
// ## 为什么不复用已有的价格规则 / 额度包批次表
//
// 价格规则描述「某个模型每 token 多少钱」，额度包批次描述「某个用户手上
// 还剩多少额度」，而商品描述的是「货架上有什么可以卖」——三者生命周期
// 完全不同。最要命的是 stock：它是**下单即扣、超时归还**的占用计数，
// 每次扣减都靠行锁（UPDATE ... WHERE stock > 0）保证不超卖。塞进任何一张
// 已有表，都会让那些表的写路径凭空带上「卖货」语义，日后没人分得清
// 「这次扣的是额度还是库存」。
//
// ## 为什么 sold 与 stock 并存而不是用「初始库存 - 剩余」算出来
//
// 因为超时归还要把 sold 减回去（见 productexpire.go）。若 sold 按
// 「累计卖出」理解，归还时就不能减，那它只能靠另一张流水表统计。
// 这里沿用设计文档口径：sold = **当前被订单占用的份数**（下单 +1，
// 超时归还 -1），它是 stock 的镜像，两者之和恒等于「已上架总量」。
//
// ## 为什么用 []string + strings.Join 而不是原始字符串
//
// DDL 里全是反引号（列名必须包裹，其中 sort 这类词在不同 MySQL 版本里
// 的保留字状态不一致），而 Go 的原始字符串字面量不能包含反引号。
// 逐行拼接（` + "`" + `）会让每行都变成噪音，反而看不出表结构。
// 一行一个元素最接近 DDL 原文，改字段时不用先解开引号迷宫。
package app

import "strings"

// schemaMigrationProductsTables 商品表建表语句
var schemaMigrationProductsTables = []string{
	strings.Join([]string{
		"CREATE TABLE IF NOT EXISTS `products` (",
		"  `id` int(10) unsigned NOT NULL AUTO_INCREMENT,",
		"  `name` varchar(100) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '商品名(如「高级月卡」)',",
		"  `kind` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT 'quota' COMMENT 'tier=档位包 quota=额度包 topup=充值；决定付款后怎么发货',",
		"  `price_fen` int(11) NOT NULL DEFAULT '0' COMMENT '售价(分)；与支付平台全程整数分，不出现浮点',",
		"  `tier_mask` tinyint(4) NOT NULL DEFAULT '0' COMMENT '解锁的档位掩码(topup 为 0)',",
		"  `token_limit` bigint(20) NOT NULL DEFAULT '0' COMMENT '额度包给的 token 量(0=不限)',",
		"  `expire_days` int(11) NOT NULL DEFAULT '0' COMMENT '有效期天数(0=永久)',",
		"  `stock` int(11) NOT NULL DEFAULT '0' COMMENT '剩余库存；扣减靠 UPDATE ... WHERE stock > 0 的行锁，绝不先查后改',",
		"  `sold` int(11) NOT NULL DEFAULT '0' COMMENT '当前被未支付订单占用的份数(下单+1 超时归还-1)',",
		"  `enabled` tinyint(4) NOT NULL DEFAULT '1' COMMENT '上架开关(0=下架，用户端不可见)',",
		"  `sort` int(11) NOT NULL DEFAULT '0' COMMENT '排序(大的排前面)',",
		"  `remark` varchar(200) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '后台备注(不对用户展示)',",
		"  `created_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,",
		"  `updated_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,",
		"  PRIMARY KEY (`id`),",
		"  KEY `idx_enabled_sort` (`enabled`, `sort`)",
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='可购买的虚拟商品(库存靠行锁扣减，不靠应用层判断)'",
	}, "\n"),
}
