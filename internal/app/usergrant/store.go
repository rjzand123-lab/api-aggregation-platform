// 额外额度的读写与缓存。
//
// 缓存策略与项目其它热路径一致（L1 进程内 + Redis 短 TTL + DB 为准）：
//
//	读：L1 3s → Redis 5s → DB
//	写：写库后**立即失效**两层缓存
//
// 为什么读缓存要这么短（3s/5s）：token_used 是随每次调用递增的计数器，
// 缓存过长会让「额度刚用完还能继续调」的窗口变大，等于变相多送额度。
// 3 秒窗口下单用户最多多花几次请求的量，可接受；但写入侧必须失效缓存，
// 否则管理员「清零额度」后要等 TTL 才生效，看起来像按钮没反应。
package usergrant

import (
	"encoding/json"
	"strconv"
	"time"
	"aiapigo/internal/mydb"
)

// Store 额外额度存储（依赖注入 App 的 DB / 缓存，避免包间循环引用）
type Store struct {
	DB    *mydb.Pool
	// L1 进程内缓存（由 app 包注入，实现见 app.ttlCache）
	L1Cache L1
	// Redis 缓存（可为 nil，nil 时只用 L1 + DB）
	Redis Redis
	// Now 当前时间（可注入以便测试）
	Now func() time.Time
}

// L1 进程内缓存最小接口（app.ttlCache 满足它）
type L1 interface {
	Get(key string) (any, bool)
	Set(key string, val any, ttl time.Duration)
	Del(key string)
}

// Redis 缓存最小接口（app 的 Redis 客户端满足它）
type Redis interface {
	Get(key string) (string, error)
	SetEX(key string, sec int, val string) error
	Del(key string) error
}

const (
	l1TTL   = 3 * time.Second
	redisTTL = 5
	cacheKeyPrefix = "grant:user:"
)

// cacheKey 某用户的额度缓存键
func cacheKey(userID int) string { return cacheKeyPrefix + strconv.Itoa(userID) }

// Get 读取某用户的额外额度
//
// 返回 (nil, nil) 表示该用户**没有**额外额度记录 —— 这是最常见的情况，
// 调用方必须把 nil 当作「无额外权限」，不能当作错误。
func (s *Store) Get(userID int) (*Grant, error) {
	if userID <= 0 {
		return nil, nil
	}
	key := cacheKey(userID)

	// L1
	if s.L1Cache != nil {
		if v, ok := s.L1Cache.Get(key); ok {
			if g, ok := v.(*Grant); ok {
				return g, nil
			}
			// 负缓存：明确标记「无记录」，避免每次穿透到 DB
			if v == nil {
				return nil, nil
			}
		}
	}
	// Redis
	if s.Redis != nil {
		if cached, err := s.Redis.Get(key); err == nil && cached != "" {
			if cached == "null" {
				if s.L1Cache != nil {
					s.L1Cache.Set(key, nil, l1TTL)
				}
				return nil, nil
			}
			var g Grant
			if json.Unmarshal([]byte(cached), &g) == nil {
				if s.L1Cache != nil {
					s.L1Cache.Set(key, &g, l1TTL)
				}
				return &g, nil
			}
		}
	}
	// DB
	if s.DB == nil {
		return nil, nil
	}
	row, err := s.DB.QueryRow(
		`SELECT id, user_id, tier_mask, token_limit, token_used, deduct_mode, expire_at, enabled
		 FROM user_extra_grants WHERE user_id = ? LIMIT 1`, userID)
	if err != nil || row == nil {
		// 无记录：写负缓存，防止每次请求都打一次 DB
		s.cacheSet(userID, nil)
		return nil, nil
	}
	g := grantFromRow(row)
	s.cacheSet(userID, g)
	return g, nil
}

// grantFromRow 行 → Grant（字段名与 SQL 列逐字一致）
func grantFromRow(row map[string]any) *Grant {
	g := &Grant{
		ID:         asInt(row["id"]),
		UserID:     asInt(row["user_id"]),
		TierMask:   asInt(row["tier_mask"]),
		TokenLimit: asInt64(row["token_limit"]),
		TokenUsed:  asInt64(row["token_used"]),
		DeductMode: NormalizeDeductMode(asInt(row["deduct_mode"])),
		Enabled:    asInt(row["enabled"]) == 1,
	}
	if v := row["expire_at"]; v != nil {
		g.ExpireAt = asString(v)
	}
	return g
}

// cacheSet 写入两层缓存（g 为 nil 时写负缓存）
func (s *Store) cacheSet(userID int, g *Grant) {
	key := cacheKey(userID)
	if g == nil {
		if s.L1Cache != nil {
			s.L1Cache.Set(key, nil, l1TTL)
		}
		if s.Redis != nil {
			s.Redis.SetEX(key, redisTTL, "null")
		}
		return
	}
	if s.L1Cache != nil {
		s.L1Cache.Set(key, g, l1TTL)
	}
	if s.Redis != nil {
		if b, err := json.Marshal(g); err == nil {
			s.Redis.SetEX(key, redisTTL, string(b))
		}
	}
}

// Invalidate 失效某用户的额度缓存（写操作后必须调用）
func (s *Store) Invalidate(userID int) {
	key := cacheKey(userID)
	if s.L1Cache != nil {
		s.L1Cache.Del(key)
	}
	if s.Redis != nil {
		s.Redis.Del(key)
	}
}
