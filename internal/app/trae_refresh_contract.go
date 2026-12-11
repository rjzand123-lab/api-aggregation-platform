// Trae 续期的「新版契约」与落库：DeviceProof 签名 + 回写数据库。
//
// 从 trae_refresh.go 按职责拆出（原文件 362 行，超 240 死线）：
//   - trae_refresh.go  过期判定 + 换令牌入口 + 旧版契约
//   - 本文件           新版契约（需签名）+ 响应解析 + 合并 + 回写
//
// 两半的分界是「要不要碰私钥」：新版契约必须用登录时那对 ECDSA 密钥签
// 六段消息，旧版不用。混在一处时，读「怎么续期」会被签名细节打断。
package app

import (
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"
)

// traeExchangeCurrent 新版契约：必须带 DeviceProof 签名
//
// 签名消息是**六段换行拼接**（不是空格），实测用空格会被上游回
// 20403 Token device not match——与「密钥不对」表现完全相同，极易误判。
func (a *App) traeExchangeCurrent(base string, cred map[string]any) (*traeExchangeResult, string) {
	priv := strings.TrimSpace(strOf(cred, "devicePrivate"))
	if priv == "" {
		return nil, "凭据里没有设备私钥，新版契约无法签名"
	}
	refresh := strings.TrimSpace(strOf(cred, "refreshToken"))
	ts := time.Now().Unix()
	nonceBytes := make([]byte, 16)
	if _, err := rand.Read(nonceBytes); err != nil {
		return nil, "生成随机串失败"
	}
	nonce := hexEncode(nonceBytes)
	msg := strings.Join([]string{"POST", traeExchangePathCurrent, traeLoginClientID, refresh,
		strconv.FormatInt(ts, 10), nonce}, "\n")
	sig, err := traeSignDeviceProof(priv, msg)
	if err != nil {
		return nil, "设备签名失败：" + err.Error()
	}

	devInfo := traeBuildDeviceInfo(
		strings.TrimSpace(strOf(cred, "deviceId")),
		strings.TrimSpace(strOf(cred, "deviceMachine")),
		traePublicKeyOf(priv), a.TraeIDEVersion(),
	)
	body, _ := json.Marshal(map[string]any{
		"ClientID":     traeLoginClientID,
		"ClientSecret": "",
		"RefreshToken": refresh,
		"DeviceInfo":   devInfo,
		"DeviceProof": map[string]any{
			"Signature": sig,
			"Timestamp": ts,
			"Nonce":     nonce,
		},
	})
	res := a.probeHTTP("POST", base+traeExchangePathCurrent, []HeaderKV{
		{"Content-Type", "application/json"},
		{"Accept", "application/json"},
		{"User-Agent", traeRefreshUA},
	}, body, traeRefreshTimeout)
	return traeParseExchange(res, "新版")
}

// traeParseExchange 解析换 token 响应（两条契约的响应形状一致）
func traeParseExchange(res *UpstreamResponse, label string) (*traeExchangeResult, string) {
	if res == nil || res.Err != nil {
		return nil, label + "网络错误"
	}
	if res.HTTP < 200 || res.HTTP >= 300 {
		return nil, label + " HTTP " + Itoa(res.HTTP)
	}
	var j map[string]any
	if json.Unmarshal(res.Body, &j) != nil {
		return nil, label + "响应不是 JSON"
	}
	if meta, ok := j["ResponseMetadata"].(map[string]any); ok {
		if em, ok := meta["Error"].(map[string]any); ok {
			if code := strOf(em, "Code"); code != "" {
				return nil, label + " 被拒（" + code + " " + strOf(em, "Message") + "）"
			}
		}
	}
	result, _ := j["Result"].(map[string]any)
	if result == nil {
		return nil, label + "响应缺少 Result"
	}
	token := strings.TrimSpace(strOf(result, "Token"))
	if token == "" {
		return nil, label + "未返回 Token"
	}
	out := &traeExchangeResult{
		Token:        token,
		RefreshToken: strings.TrimSpace(strOf(result, "RefreshToken")),
		// 字段名是 TokenExpireAt（毫秒），不是旧代码读的 ExpiredAt——
		// 那个字段上游根本不返回，所以历史凭据的 expiresAtMs 恒为空，
		// 程序永远不知道它已过期，只能等上游回 401 才发现。
		TokenExpireAt: int64(floatOf(result, "TokenExpireAt")),
		RefreshExpAt:  int64(floatOf(result, "RefreshExpireAt")),
	}
	return out, ""
}

// traeMergeRefreshed 把换到的新值合并进原凭据（保留 userId/username 等身份字段）
func traeMergeRefreshed(cred map[string]any, res *traeExchangeResult) map[string]any {
	out := map[string]any{}
	for k, v := range cred {
		out[k] = v
	}
	out["token"] = res.Token
	// 刷新令牌会轮换：上游给了新值必须换掉，否则下一次续期用旧值会被拒
	if res.RefreshToken != "" {
		out["refreshToken"] = res.RefreshToken
	}
	if res.TokenExpireAt > 0 {
		out["expiresAtMs"] = res.TokenExpireAt
	} else if exp := TraeJWTExp(res.Token); exp > 0 {
		out["expiresAtMs"] = exp * 1000
	}
	if res.RefreshExpAt > 0 {
		out["refreshExpiresAtMs"] = res.RefreshExpAt
	}
	// 续期后顺手补身份字段：存量凭据多数没有 userId，补上才能让上游
	// 认得出账号（否则模型目录拿不到，表现为「Trae 变呆」）。
	if uid := TraeUserIDFromToken(res.Token); uid != "" {
		out["userId"] = uid
	}
	out["refreshedAt"] = time.Now().Format("2006-01-02 15:04:05")
	return out
}

// TraeRefreshAndPersist 续期并回写数据库（Redis 短锁防并发轮换失效）
//
// sourceKeyID <= 0 时只换不发（调用方自己处理），返回 nil 表示没换成。
// 抢不到锁返回原凭据（大概率另一个进程正在刷，下次请求自然读到新值）。
func (a *App) TraeRefreshAndPersist(cred map[string]any, sourceKeyID int) map[string]any {
	if cred == nil {
		return nil
	}
	if sourceKeyID <= 0 {
		fresh, _ := a.TraeExchangeToken(cred)
		return fresh
	}
	lockKey := "trae_refresh_lock:" + strconv.Itoa(sourceKeyID)
	locked, err := a.Redis.SetNX(lockKey, "1")
	if err != nil || !locked {
		return cred
	}
	a.Redis.Expire(lockKey, traeRefreshLockTTL)
	defer a.Redis.Del(lockKey)

	fresh, msg := a.TraeExchangeToken(cred)
	if fresh == nil {
		// 只记账号行 id 与失败原因摘要，不记任何凭据内容
		log.Printf("Trae 续期失败: 账号%d %s", sourceKeyID, msg)
		return cred
	}
	raw, _ := json.Marshal(fresh)
	enc, eerr := a.KeyEncrypt(string(raw))
	if eerr != nil {
		log.Printf("Trae 续期回写失败: 账号%d 加密不可用", sourceKeyID)
		return fresh
	}
	if _, _, uerr := a.DB.Exec("UPDATE source_keys SET key_value = ? WHERE id = ?", enc, sourceKeyID); uerr != nil {
		log.Printf("Trae 续期回写失败: 账号%d 写库错误", sourceKeyID)
		return fresh
	}
	// 回写后清缓存：否则后续请求仍读到刷新前的 token
	if row, qerr := a.DB.QueryRow("SELECT source_id FROM source_keys WHERE id = ?", sourceKeyID); qerr == nil && row != nil {
		if sid := intOf(row, "source_id"); sid > 0 {
			a.invalidateSourceKeys(sid)
		}
	}
	return fresh
}

// traeSignDeviceProof 用 P-256 私钥对签名消息做 ECDSA-SHA256，输出 base64
func traeSignDeviceProof(privPEM, message string) (string, error) {
	block, _ := pem.Decode([]byte(privPEM))
	if block == nil {
		return "", fmt.Errorf("私钥不是 PEM 格式")
	}
	keyAny, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return "", err
	}
	key, ok := keyAny.(*ecdsa.PrivateKey)
	if !ok {
		return "", fmt.Errorf("私钥不是 ECDSA")
	}
	sum := sha256.Sum256([]byte(message))
	sig, err := ecdsa.SignASN1(rand.Reader, key, sum[:])
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(sig), nil
}

// traePublicKeyOf 从私钥推出公钥 PEM（DeviceInfo.DevicePublicKey 需要）
//
// 取不到时返回空串：官方在拿不到公钥时也是空，留空合法，不编造。
func traePublicKeyOf(privPEM string) string {
	block, _ := pem.Decode([]byte(privPEM))
	if block == nil {
		return ""
	}
	keyAny, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return ""
	}
	key, ok := keyAny.(*ecdsa.PrivateKey)
	if !ok {
		return ""
	}
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return ""
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}
