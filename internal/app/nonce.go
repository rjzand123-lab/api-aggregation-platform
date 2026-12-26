// GET 签名 nonce 防重放存储（阶段 7 T7.14）：used_nonces 主键 = scope+":"+nonce 去重。
// 契约：X-Signature t/nonce/v1，签名串 ts.nonce.body，时间窗 ±300s，nonce 一次性。
package app

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log"
	"time"

	"aiapigo/internal/mydb"
)

// SignatureWindowSeconds 签名时间窗（秒）：|now - ts| 超过即拒绝
const SignatureWindowSeconds int64 = 300

// NonceMaxLen nonce 最大长度（used_nonces.nonce 是 varchar(64)）
const NonceMaxLen = 64

// nonceMinLen nonce 最小长度：太短（如 "1"）等于没有熵，客户端能互相撞
const nonceMinLen = 8

// usedNonceKey 把 scope 与 nonce 拼成主键：sha256(scope|nonce) 的前 64 位 hex，
// 保证总长 <=64 且不会因分隔符拼接歧义（"a:b"+"c" 与 "a"+"b:c" 区分开）。
func usedNonceKey(scope, nonce string) string {
	sum := sha256.Sum256([]byte(scope + "|" + nonce))
	return hex.EncodeToString(sum[:16])
}

// NonceValid 校验 nonce 形态：去空白后长度在 [8, 64] 且只含 ASCII 可见字符。
func NonceValid(nonce string) bool {
	if len(nonce) < nonceMinLen || len(nonce) > NonceMaxLen {
		return false
	}
	for i := 0; i < len(nonce); i++ {
		c := nonce[i]
		if c < 0x21 || c > 0x7e {
			return false
		}
	}
	return true
}

// ConsumeNonce 原子占用一个 nonce：成功返回 nil；重复/DB 故障返回错误。
//
// 实现：INSERT 主键冲突即拒绝（唯一键保证原子性）；不依赖清理任务保证安全。
// 失败 fail-closed：DB 不可用时拒绝请求，而不是放行（宁可 401 也不放重放）。
func (a *App) ConsumeNonce(scope, nonce string) error {
	if a == nil || a.DB == nil {
		return errors.New("nonce 存储不可用")
	}
	if !NonceValid(nonce) {
		return errors.New("nonce 格式非法")
	}
	_, _, err := a.DB.Exec(
		"INSERT INTO `used_nonces` (`nonce`, `expires_at`) VALUES (?, ?)",
		usedNonceKey(scope, nonce), a.Now().Add(time.Duration(SignatureWindowSeconds)*time.Second).Format("2006-01-02 15:04:05"))
	if err == nil {
		return nil
	}
	var me *mydb.Err
	if errors.As(err, &me) && me.Code == 1062 {
		return errors.New("nonce 已使用")
	}
	return err
}

// CleanupExpiredNonces 清理过期 nonce（返回删除条数）；DB 不可用返回 0。
func (a *App) CleanupExpiredNonces() int {
	if a == nil || a.DB == nil {
		return 0
	}
	n, _, err := a.DB.Exec("DELETE FROM `used_nonces` WHERE `expires_at` < ?",
		a.Now().Format("2006-01-02 15:04:05"))
	if err != nil {
		log.Printf("[nonce] 清理过期 nonce 失败：%v", err)
		return 0
	}
	return int(n)
}
