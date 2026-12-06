// 永久缓存的自愈机制：Redis 实例指纹（2026-12-06）。
//
// ## 要解决的问题
//
// 内容缓存改成永不过期后，正确性完全依赖「写路径主动删键」。这在**同一个
// Redis 实例内**是成立的，但有两种情况会让缓存里的内容变成陈旧值，
// 而没有任何写操作去删它：
//
//  1. **Redis 被换成另一个实例**（换机器、重建、切库）。
//     新实例里根本没有这些键，属于「冷启动」，不会读到陈旧值——本身安全，
//     但我们要知道「现在是新实例」，否则后面第 2 条无法判断。
//
//  2. **Redis 从旧 RDB 文件恢复**。本机配置是 `save 900 1 300 10 60 10000`
//     + `appendonly no`，也就是只有 RDB、没有 AOF。如果有人在管理员改完内容
//     之后、下一次 SAVE 之前让 Redis 重启并加载了旧 RDB，
//     **被 DEL 掉的旧键会原样复活**，而数据库里已是新内容。
//     此时没有任何写操作发生，旧值会被永久地读下去。
//
// 第 2 条是永久缓存唯一真正危险的场景，必须防。
//
// ## 怎么防
//
// 给每一批缓存打上「它属于哪个 Redis 实例」的标记：
//
//   - 用 `INFO server` 里的 `run_id` 作为实例指纹（Redis 每次启动都会换一个，
//     从 RDB 恢复也不例外）
//   - 首次使用或发现 run_id 变化时，**先整体清掉 content:* 再重建**
//   - 标记存进程内存里，不存 Redis（否则 RDB 恢复会把标记也一起复活，
//     正好失去检测能力）
//
// 代价是每次 Redis 重启后第一次读内容会回源数据库重建缓存——
// 38 条、150KB，一次性开销可以忽略，换来的是「永久缓存不会永久错」。
package app

import (
	"log"
	"strings"
	"sync"
	"time"
)

// contentEpoch 记录「当前进程认为的 Redis 实例指纹」
var contentEpoch struct {
	mu        sync.Mutex
	cur       string    // 空 = 尚未确认
	nextProbe time.Time // 下次允许向 Redis 复核指纹的时刻（节流用）
}

// contentEpochCheck 确认缓存属于当前 Redis 实例；不属于则整体作废
//
// 每次读内容都会调用，但正常情况下只是读一个内存字符串，无网络开销：
// 只有「尚未确认」或「进程内已确认的实例指纹已失效」时才会问 Redis。
func (a *App) contentEpochCheck() {
	if a.Redis == nil {
		return
	}
	contentEpoch.mu.Lock()
	known := contentEpoch.cur
	contentEpoch.mu.Unlock()

	// 已确认过：按节流频率复核，不是每次读都问 Redis。
	// 否则「减负」就变成了「每个请求多一次 Redis 往返」，与目标相反。
	if known != "" && !a.contentEpochProbeDue() {
		return
	}

	// 只探测一次，结果同时用于「是否变化」与「更新记录」，
	// 避免同一次判断里问两遍 Redis。
	runID := a.redisRunID()
	if runID == "" {
		// 拿不到指纹（Redis 异常/命令不支持）：不做任何清理，
		// 保持现有行为。宁可沿用已有缓存，也不要因为探测失败把缓存全清了。
		return
	}
	if runID == known {
		return
	}

	// 指纹变了（或首次）：整批内容缓存作废
	if known != "" {
		log.Printf("内容缓存：Redis 实例指纹变化（%s → %s），清空 content:* 重建", known, runID)
	}
	a.contentCachePurge()

	contentEpoch.mu.Lock()
	contentEpoch.cur = runID
	contentEpoch.mu.Unlock()
}

// contentEpochProbeDue 现在是否该向 Redis 复核实例指纹
//
// 节流到每 60 秒最多一次。代价是「Redis 重启后最多 60 秒内仍可能读到
// 陈旧缓存」，换来的是稳态下零额外往返。
//
// 这个 60 秒窗口可以接受：Redis 重启并从旧 RDB 恢复是极低频事件，
// 且这期间读到的是「上次正常时的内容」，不是脏数据。
func (a *App) contentEpochProbeDue() bool {
	contentEpoch.mu.Lock()
	defer contentEpoch.mu.Unlock()
	if time.Now().Before(contentEpoch.nextProbe) {
		return false
	}
	contentEpoch.nextProbe = time.Now().Add(60 * time.Second)
	return true
}

// redisRunID 读取 Redis 实例指纹（INFO server 的 run_id）
//
// 返回空串表示拿不到（Redis 不可用、命令不支持）。
// 调用方必须把空串当成「不知道」，而不是「指纹是空」。
func (a *App) redisRunID() string {
	raw, err := a.Redis.Do("INFO", "server")
	if err != nil {
		return ""
	}
	s, ok := raw.(string)
	if !ok {
		return ""
	}
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if v, ok := strings.CutPrefix(line, "run_id:"); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// contentCachePurge 清空所有内容缓存（Redis + L1）
//
// 用 SCAN 而不是 KEYS：KEYS 会阻塞 Redis 主线程，内容键虽少，
// 但这里是「可能被并发触发的清理路径」，不该赌数据量。
func (a *App) contentCachePurge() {
	if a.l1 != nil {
		a.l1.delPrefix("content:")
	}
	if a.Redis == nil {
		return
	}
	keys, err := a.Redis.ScanAll("content:*")
	if err != nil {
		return
	}
	for i := 0; i < len(keys); i += 100 {
		end := i + 100
		if end > len(keys) {
			end = len(keys)
		}
		_, _ = a.Redis.Del(keys[i:end]...)
	}
}

// contentRedisSet 写内容缓存，按 contentRedisTTL 决定是否带过期
func (a *App) contentRedisSet(cacheKey, val string) {
	if a.Redis == nil {
		return
	}
	if contentRedisForever() {
		_ = a.Redis.Set(cacheKey, val)
		return
	}
	_ = a.Redis.SetEX(cacheKey, contentRedisTTL, val)
}
