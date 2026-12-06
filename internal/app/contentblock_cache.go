// 内容缓存的参数与格式工具（contentblock.go 按职责拆分出来）。
//
// 为什么单独一个文件：contentblock.go 加到 209 行，超过 200 目标线。
// 拆分依据是职责——这里定义「缓存怎么配置、格式怎么判定」，
// 而 contentblock.go 只负责「读的顺序」，两者改动的理由不同。
package app

import "time"

// 缓存参数
const (
	// contentL1TTL 进程内缓存时长。
	//
	// 5 秒是有意的短周期：L1 无法被其它实例的写操作通知到，
	// 它只能靠「自己过期」来收敛。多实例部署时，A 实例改了内容，
	// B 实例的 L1 最多 5 秒后才看到新值。
	contentL1TTL = 5 * time.Second

	// contentRedisTTL Redis 缓存时长：**-1 表示永不过期**（Redis PERSIST 语义）。
	//
	// 为什么敢用永久缓存（2026-12-06，用户明确要求「最大程度降低数据库压力」）：
	//
	//	1. 正确性不依赖过期，依赖「写路径主动删键」——ContentSave /
	//	   ContentSetEnabled / ContentDelete / 导入 全都走 ContentInvalidate，
	//	   这是唯一入口，不存在「改了库忘了删缓存」的路径。
	//	2. 内容块是**低频写、高频读**的静态正文：一天改不了几次，
	//	   却要被每个访问者读。过期时间对它没有任何保护价值，
	//	   只会让「恰好过期的那一次读」去撞数据库。
	//	3. 量极小：38 条 × 平均 4KB ≈ 150KB，永久驻留对内存无压力
	//	   （实测 Redis 当前仅用 1.26MB）。
	//
	// 代价与兜底见 contentblock_epoch.go 的 Redis 实例指纹机制：
	// 实例被换掉或从旧 RDB 恢复时，缓存里的内容可能是陈旧的，
	// 指纹变化会让它整体作废、自动回源重建。
	contentRedisTTL = -1
)

// contentRedisForever 缓存是否永久有效
//
// 单独抽出来是为了让「-1 = 永久」这个约定只有一处定义：
// SetEX 传 -1 会被 Redis 当成非法 TTL 报错，必须改走 SET（不带 EX）。
func contentRedisForever() bool { return contentRedisTTL < 0 }

// ContentFormatAllowed 格式是否在白名单内
//
// 为什么只给 html / text：正文最终要进浏览器，允许任意格式等于把
// XSS 防线交给管理员手滑。html 走后台白名单清洗（见 httpsrv 侧），
// text 由前端转义后渲染。
func ContentFormatAllowed(f string) bool {
	switch f {
	case ContentFormatHTML, ContentFormatText:
		return true
	}
	return false
}
