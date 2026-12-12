// 会话级熔断：同一会话触发过一次拦截后，后续请求不再逐条判定。
//
// 上游是「50 次违规即封号」，任何一次漏放都可能是最后一次。逐条判定意味着
// 攻击者可以反复试探、只要有一次绕过就成功；本文件不追求精确，只追求
// 「攻击者拿不到第二次机会」。三条硬约束见各常量处的注释。
package app

import (
	"errors"
	"strings"

	"aiapigo/internal/redisclient"
)

const (
	// moderationCircuitPrefix Redis 键前缀，与项目其它键共用全局前缀
	moderationCircuitPrefix = "modcircuit:"
	// moderationCircuitTTL 熔断有效期（秒），6 小时
	moderationCircuitTTL = 6 * 60 * 60
	// moderationCircuitMaxKeyLen 会话键长度上限，防止超长键撑爆 Redis 键空间
	moderationCircuitMaxKeyLen = 256
)

// moderationCircuitKey 归一化会话键并拼出 Redis 键；空键返回空串表示不参与熔断。
func moderationCircuitKey(sessionKey string) string {
	key := strings.TrimSpace(sessionKey)
	if key == "" || len(key) > moderationCircuitMaxKeyLen {
		// 超长键不熔断：它更可能是脏数据而不是真实会话，熔断它等于误伤。
		return ""
	}
	return moderationCircuitPrefix + key
}

// ModerationCircuitOpen 该会话是否已进入熔断（触发过一次拦截后为 true）。
//
// Redis 不可用、键缺失或读失败一律返回 false：熔断设施故障时放行，
// 由原有的逐条判定照常把关，不允许「读不到状态」变成「全部拦下」。
func (a *App) ModerationCircuitOpen(sessionKey string) bool {
	key := moderationCircuitKey(sessionKey)
	if key == "" || a == nil || a.Redis == nil {
		return false
	}
	v, err := a.Redis.Get(key)
	if err != nil {
		return false
	}
	return strings.TrimSpace(v) != ""
}

// ModerationCircuitTrip 标记该会话已触发过拦截。会话标记为空时不做任何事。
//
// 重复触发用 SETEX 覆盖写，等于给已有熔断续期——同一会话在被熔断期间
// 又触发拦截说明攻击仍在继续，此时延长而不是缩短封锁是符合直觉的。
func (a *App) ModerationCircuitTrip(sessionKey string, reason string) {
	key := moderationCircuitKey(sessionKey)
	if key == "" || a == nil || a.Redis == nil {
		return
	}
	val := strings.TrimSpace(reason)
	if val == "" {
		val = "risk:block"
	}
	if len(val) > 512 {
		val = val[:512]
	}
	_ = a.Redis.SetEX(key, moderationCircuitTTL, val)
}

// ModerationCircuitReset 清掉熔断（后台解封单个会话用）。
//
// 返回是否确实删除了一条记录；会话标记为空、Redis 不可用或记录不存在都返回 false。
func (a *App) ModerationCircuitReset(sessionKey string) bool {
	key := moderationCircuitKey(sessionKey)
	if key == "" || a == nil || a.Redis == nil {
		return false
	}
	n, err := a.Redis.Del(key)
	if err != nil && !errors.Is(err, redisclient.ErrNil) {
		return false
	}
	return n > 0
}
