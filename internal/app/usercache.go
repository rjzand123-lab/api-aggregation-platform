// 用户行进程内缓存（2026-12-07 审查 #3）。
//
// ## 问题
//
// AuthBearer 的 L1/L2 缓存只缓存了 client_keys 行；命中后仍走
// resolveUserInto → UserByID → 裸 SELECT * FROM users，等于每个 /v1 请求
// 都多一次 MySQL 往返，把整个网关并发压到「PoolSize / 每请求查询数」量级。
//
// ## 方案
//
// 用户行按 user:<id> 缓存 5s，与 auth: 缓存同生命周期：
//   - 鉴权命中缓存时，用户行也命中 → 0 次 SELECT users；
//   - 管理员改等级/开关/禁用时 CacheClear("keys") 一并清 user: 前缀（见 app_part2.go），
//     立即生效，不吃 5s TTL 的亏。
//
// ## 为什么 5s、以及它能容忍的陈旧面
//
// Client.User 里的 level/relay/rpm 等判定字段本就允许短窗口陈旧（权限变更
// 走 CacheClear 立即失效）；balance 也是从这里读（余额门/透支门），
// 最多陈旧 5s，透支由 MaxNegativeBalanceYuan 兜底——这与 stream_overdraft.go
// 头注释「余额取自密钥缓存里的用户行、不额外查库」的设计意图一致。
//
// 用户被禁用/删除时**不缓存负结果**：UserByID 的查询带 enabled=1 过滤，
// 未命中即回源，保证禁用最迟一个 5s 窗口内生效（配合 CacheClear 即时失效）。
package app

import "time"

// userCacheTTL 用户行缓存时长。见文件头「为什么 5s」。
const userCacheTTL = 5 * time.Second

// UserByIDCached 带进程内缓存的 UserByID。
//
// 缓存只是加速层：未命中/被淘汰时回源，语义与 UserByID 完全一致。
func (a *App) UserByIDCached(id int) (map[string]any, error) {
	key := "user:" + itoa(id)
	if a.l1 != nil {
		if v, ok := a.l1.get(key); ok {
			if m, ok := v.(map[string]any); ok {
				return m, nil
			}
		}
	}
	row, err := a.UserByID(id)
	if err != nil || row == nil {
		return row, err
	}
	if a.l1 != nil {
		a.l1.set(key, row, userCacheTTL)
	}
	return row, nil
}
