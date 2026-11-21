// 客户端密钥鉴权（Bearer / x-api-key）+ 三级缓存（L1 进程内 10s → Redis 15s → DB）。
//
// 严格对齐 PHP 的 common/auth.php auth_bearer() 与 common/auth-cache.php：
//   - 密钥以 key_value 列存 "h:"+sha256(明文)，比较用哈希而非明文
//   - 命中缓存要恢复 user 子对象；用户被禁用/删除则密钥失效
//   - 无效密钥做负缓存（L1 3s / Redis 5s）防暴力枚举
//   - key_type=NULL 表示超级密钥（不绑定用户），全权限
package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"
)

// Client 认证后的客户端上下文
type Client struct {
	Key    map[string]any // client_keys 全字段
	User   map[string]any // 绑定用户；nil = 超级密钥
	KeyID  int
	UserID *int
	KeyType *int
	TierMask int
}

// ExtractClientKey 取出请求里携带的客户端密钥明文
// 兼容 OpenAI（Authorization: Bearer）与 Anthropic（x-api-key）两种方式
// —— Claude Code 等官方客户端只发 x-api-key + anthropic-version。
func ExtractClientKey(authorization, xAPIKey string) string {
	auth := strings.TrimSpace(authorization)
	if auth == "" {
		return strings.TrimSpace(xAPIKey)
	}
	const bearer = "bearer "
	if len(auth) > len(bearer) && strings.EqualFold(auth[:len(bearer)], bearer) {
		return strings.TrimSpace(auth[len(bearer):])
	}
	// 不是 Bearer 形式时，仍回退到 x-api-key
	if k := strings.TrimSpace(xAPIKey); k != "" {
		return k
	}
	return ""
}

// HashKey 密钥明文 → 库中存储值
func HashKey(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return "h:" + hex.EncodeToString(sum[:])
}

// AuthBearer 验证密钥，返回客户端上下文；失败返回 nil
func (a *App) AuthBearer(plain string) *Client {
	if plain == "" {
		return nil
	}
	keyHash := HashKey(plain)
	l1Key := "auth:" + keyHash

	// L1
	if v, ok := a.l1.get(l1Key); ok {
		if _, isNeg := v.(negSentinel); isNeg {
			return nil
		}
		if m, ok := v.(map[string]any); ok {
			return a.resolveClient(m)
		}
	}
	// L2
	if cached, err := a.Redis.Get("auth:" + keyHash); err == nil {
		if cached == "null" {
			a.l1.setNeg(l1Key, 3*time.Second)
			return nil
		}
		var row map[string]any
		if json.Unmarshal([]byte(cached), &row) == nil {
			a.l1.set(l1Key, row, 10*time.Second)
			return a.resolveClient(row)
		}
	}
	// L3 DB
	row, err := a.DB.QueryRow("SELECT * FROM client_keys WHERE key_value = ? LIMIT 1", keyHash)
	if err != nil || intOf(row, "enabled") != 1 {
		a.authCacheNegative(l1Key)
		return nil
	}
	a.resolveUserInto(row)
	if len(row) == 0 {
		return nil // 绑定用户已失效 → 密钥失效
	}
	toCache := copyWithout(row, "user")
	if b, err := json.Marshal(toCache); err == nil {
		a.Redis.SetEX("auth:"+keyHash, 15, string(b))
	}
	a.l1.set(l1Key, toCache, 10*time.Second)
	return a.resolveClient(row)
}

// resolveClient 由缓存行恢复 Client（含 user 校验）
func (a *App) resolveClient(row map[string]any) *Client {
	m := copyMap(row)
	a.resolveUserInto(m)
	if len(m) == 0 {
		return nil
	}
	return buildClient(m)
}

// resolveUserInto 恢复 user 子对象：绑定用户则查库校验，用户被禁用/删除返回 nil
// （与 PHP auth_resolve_user 一致：密钥随用户一起失效）
func (a *App) resolveUserInto(row map[string]any) {
	if row == nil {
		return
	}
	uid := intPtrOf(row, "user_id")
	if uid == nil {
		row["user"] = nil // 超级密钥
		return
	}
	user, err := a.UserByID(*uid)
	if err != nil || user == nil {
		// 用户不存在/禁用 → 密钥失效
		for k := range row {
			delete(row, k)
		}
		return
	}
	row["user"] = user
}

// buildClient 组装认证上下文
func buildClient(row map[string]any) *Client {
	if len(row) == 0 {
		return nil
	}
	c := &Client{Key: row, KeyID: intOf(row, "id")}
	c.UserID = intPtrOf(row, "user_id")
	if u, ok := row["user"].(map[string]any); ok {
		c.User = u
	}
	c.KeyType = intPtrOf(row, "key_type")
	c.TierMask = KeyTierMask(row)
	return c
}

// authCacheNegative 缓存无效密钥，防暴力枚举反复查库
// 注意 Redis 键必须与读取键一致（PHP 侧曾有 'auth:auth:xxx' 错位 bug）
func (a *App) authCacheNegative(l1Key string) {
	a.l1.setNeg(l1Key, 3*time.Second)
	// l1Key 形如 "auth:<hash>"，与 L2 读取键同名，必须一致（PHP 曾有 auth:auth: 错位 bug）
	a.Redis.SetEX(l1Key, 5, "null")
}

// UserByID 查用户（仅启用中的）
func (a *App) UserByID(id int) (map[string]any, error) {
	row, err := a.DB.QueryRow("SELECT * FROM users WHERE id = ? AND enabled = 1 LIMIT 1", id)
	if err != nil {
		return nil, err
	}
	return row, nil
}

func copyMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func copyWithout(m map[string]any, skip string) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		if k == skip {
			continue
		}
		out[k] = v
	}
	return out
}
