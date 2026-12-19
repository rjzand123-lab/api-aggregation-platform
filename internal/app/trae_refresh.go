// Trae 凭据续期（protocol=trae 专用）。
package app

import (
	"encoding/json"
	"strings"
	"time"
)

const (
	// traeRefreshTimeout 单次续期请求超时
	traeRefreshTimeout = 20 * time.Second
	// traeRefreshLockTTL 并发锁持有秒数（覆盖最坏两次请求 + 回写）
	traeRefreshLockTTL = 30
	// traeRefreshAhead 提前多久续期（秒）
	//
	// 不能等到期了再刷：流式请求可能持续几分钟，期间 token 过期会被上游
	// 拦腰截断。提前 10 分钟留出余量。
	traeRefreshAhead = 600
	// traeExchangePathLegacy 旧版契约路径（实测对生产账号仍全部有效）
	traeExchangePathLegacy = "/cloudide/api/v3/trae/oauth/ExchangeToken"
	// traeExchangePathCurrent 新版契约路径（强制 DeviceProof 签名）
	traeExchangePathCurrent = "/trae/api/v3/oauth/ExchangeToken"
)

// TraeNeedsRefresh 凭据是否该续期
//
// 过期时间取两处：显式的 expiresAtMs（续期后写入）优先，其次是 token 自身
// 的 JWT exp。两者都拿不到时返回 false——**不能返回 true**：那会让每个请求
// 都触发一次续期请求，既慢又吃上游风控，而真正该由上游判定是否可用。
func TraeNeedsRefresh(cred map[string]any) bool {
	ms := traeCredExpiryMs(cred)
	if ms <= 0 {
		return false
	}
	return ms/1000-time.Now().Unix() < traeRefreshAhead
}

// traeCredExpiryMs 凭据的过期时间（毫秒）
//
// 优先级：expiresAtMs → JWT exp。历史凭据都没有 expiresAtMs（旧代码读的
// 字段名 ExpiredAt 上游根本不返回），只有 JWT 里可靠地带着 exp——这正是
// 「账号早已过期、程序却以为它还好」的根因。
func traeCredExpiryMs(cred map[string]any) int64 {
	if ms := traeExpiresAtMs(cred); ms > 0 {
		return ms
	}
	if exp := TraeJWTExp(strOf(cred, "token")); exp > 0 {
		return exp * 1000
	}
	return 0
}

// traeExpiresAtMs 凭据里显式记录的过期时间（毫秒），容忍 float/int 两种落库形态
func traeExpiresAtMs(cred map[string]any) int64 {
	if ms := int64(intOf(cred, "expiresAtMs")); ms > 0 {
		return ms
	}
	if f := floatOf(cred, "expiresAtMs"); f > 0 {
		return int64(f)
	}
	return 0
}

// TraeExchangeToken 用 refreshToken 换新 token（纯网络，不落库）
//
// 返回新凭据（已合并 userId/username 等旧字段）或错误文案。调用方负责回写。
func (a *App) TraeExchangeToken(cred map[string]any) (map[string]any, string) {
	refresh := strings.TrimSpace(strOf(cred, "refreshToken"))
	if refresh == "" {
		return nil, "凭据里没有 refreshToken，无法自动续期（请重新扫码登录或上传 storage.json）"
	}
	base := TraeAccountBase(cred)
	if !TraeGatewayAllowed(base) {
		return nil, "账号网关不是官方域名，已拒绝续期（安全策略）"
	}

	// 旧版契约在前：一条请求、实测对生产账号全部有效
	res, msg := a.traeExchangeLegacy(base, refresh, cred)
	if res == nil {
		// 旧版失败再试新版（需要设备私钥签名）
		res2, msg2 := a.traeExchangeCurrent(base, cred)
		if res2 == nil {
			return nil, "续期失败（旧版：" + msg + "；新版：" + msg2 + "）"
		}
		res = res2
	}
	return traeMergeRefreshed(cred, res), ""
}

// traeExchangeResult 一次换 token 的结果（两条契约共用）
type traeExchangeResult struct {
	Token         string
	RefreshToken  string
	TokenExpireAt int64 // 毫秒
	RefreshExpAt  int64 // 毫秒
}

// traeExchangeLegacy 旧版契约：ClientSecret "-"、无设备签名
//
// 对齐 trae2api / trae-cn-ref 的实测实现：
// POST {accountBase}/cloudide/api/v3/trae/oauth/ExchangeToken
// {"ClientID","RefreshToken","ClientSecret":"-","UserID":""}
func (a *App) traeExchangeLegacy(base, refresh string, cred map[string]any) (*traeExchangeResult, string) {
	body, _ := json.Marshal(map[string]any{
		"ClientID":     traeLoginClientID,
		"RefreshToken": refresh,
		"ClientSecret": "-",
		"UserID":       "",
	})
	res := a.probeHTTP("POST", base+traeExchangePathLegacy, []HeaderKV{
		{"Content-Type", "application/json"},
		{"Accept", "application/json"},
		{"User-Agent", traeClientUA(cred)},
	}, body, traeRefreshTimeout)
	return traeParseExchange(res, "旧版")
}

// traeClientUA 客户端标识（与聊天链路同一个 Trae/<构建号>）
func traeClientUA(cred map[string]any) string {
	return "Trae/" + Itoa(traeVersionCodeOf(cred))
}
