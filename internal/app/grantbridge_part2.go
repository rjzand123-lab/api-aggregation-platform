// 本文件由 grantbridge.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"aiapigo/internal/app/usergrant"
	"aiapigo/internal/redisclient"
	"time"
)

// GrantPriceFactor 本次请求的最终价格系数
//
// 参数 usedExtra 表示「本次调用是否真的用到了额外档位」（即调用了超出
// 原等级范围的模型）。只有 true 时才考虑额外额度的扣费模式。
//
// 多批次语义：取所有有效批次里**最优惠**的扣费模式（系数最低），
// 不叠加相乘（与等级折扣也是取最低）。
func (a *App) GrantPriceFactor(c *Client, usedExtra bool) float64 {
	levelFactor := 1.0
	var g *usergrant.Grant
	if c != nil && c.UserID != nil && *c.UserID > 0 {
		if u := c.User; u != nil {
			levelFactor = usergrant.LevelFactor(intOf(u, "level"))
		}
		g = a.UserGrant(*c.UserID)
	}
	return usergrant.PriceFactor(levelFactor, g, usedExtra)
}

// GrantAddBatch 新增一份额度（追加，不影响已有批次）
func (a *App) GrantAddBatch(g *usergrant.Grant) error {
	return a.grantStore().AddBatch(g)
}

// GrantUpdateBatch 修改指定批次的配置（不改已用量）
func (a *App) GrantUpdateBatch(g *usergrant.Grant) error {
	return a.grantStore().UpdateBatch(g)
}

// GrantDeleteBatch 删除指定批次
func (a *App) GrantDeleteBatch(userID, batchID int) error {
	return a.grantStore().DeleteBatch(userID, batchID)
}

// GrantDelete 彻底收回该用户的**全部**额度
func (a *App) GrantDelete(userID int) error {
	return a.grantStore().DeleteAll(userID)
}

// GrantResetUsed 清零**全部批次**的已用量
func (a *App) GrantResetUsed(userID int) error {
	return a.grantStore().ResetUsedAll(userID)
}

// GrantResetUsedBatch 清零**指定批次**的已用量
func (a *App) GrantResetUsedBatch(userID, batchID int) error {
	return a.grantStore().ResetUsedBatch(userID, batchID)
}

// GrantSetUsedBatch 直接设置指定批次的已用量（人工校正 / 端到端验证用）
//
// 正常消耗走 GrantConsume 的 FIFO 原子自增；这个入口用于「把额度改成已用尽」
// 这种人工操作（UpdateBatch 刻意不覆盖 token_used）。
func (a *App) GrantSetUsedBatch(userID, batchID int, used int64) error {
	return a.grantStore().SetUsedBatch(userID, batchID, used)
}

// ---------------------------------------------------------------- 适配器

// l1Adapter 把 app.ttlCache 适配成 usergrant.L1
type l1Adapter struct{ c *ttlCache }

func (l l1Adapter) Get(key string) (any, bool) { return l.c.get(key) }
func (l l1Adapter) Set(key string, val any, ttl time.Duration) {
	l.c.set(key, val, ttl)
}
func (l l1Adapter) Del(key string) { l.c.del(key) }

// redisAdapter 把 redisclient.Pool 适配成 usergrant.Redis
//
// 注意 Del 的签名差异：Pool.Del 接受可变参数并返回 (int64, error)，
// 而接口只需要「删掉一个键」，因此这里吞掉返回值，只透传错误。
type redisAdapter struct{ c *redisclient.Pool }

func (r redisAdapter) Get(key string) (string, error) { return r.c.Get(key) }
func (r redisAdapter) SetEX(key string, sec int, v string) error {
	return r.c.SetEX(key, sec, v)
}
func (r redisAdapter) Del(key string) error {
	_, err := r.c.Del(key)
	return err
}
