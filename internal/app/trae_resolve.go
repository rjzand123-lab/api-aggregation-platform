// Trae 凭据解析 + 按需续期（protocol=trae 的单一入口）。
//
// 职责：把「明文凭据 → 可用凭据」这一步收口。所有需要用到 Trae 凭据的
// 地方（转发、积分、签到、探活、账号列表）都应走这里，而不是各自
// 直接调 TraeParseCredential——否则续期逻辑要复制 N 份，漏一处就是
// 「某条链路还在用过期 token」。
//
// 与 WorkBuddy / Qoder 同一形态：
//   - WorkBuddy: WorkBuddyResolveCredential
//   - Qoder:     QoderResolveCredential
//   - Trae:      TraeResolveCredential（本文件）
//
// 安全：凭据只在内存流转，不打印、不返回 token 原文。
package app

// TraeResolveCredential 解析凭据，必要时续期并回写
//
// sourceKeyID 是 source_keys.id：续期成功后回写该行并清缓存。
// 传 0 表示没有可回写的行（如纯校验场景），此时仍会尝试续期但结果只在内存。
//
// 续期失败的降级策略：**返回原凭据**而不是 nil。
// 理由：原凭据可能只是本地时钟偏差，上游仍然认；直接判死会让本来能用的
// 账号被拦在本地。真正的可用性由后续上游响应决定。
func (a *App) TraeResolveCredential(plainKey string, sourceKeyID int) map[string]any {
	cred := TraeParseCredential(plainKey)
	if cred == nil {
		return nil
	}
	if !TraeNeedsRefresh(cred) {
		return cred
	}
	fresh := a.TraeRefreshAndPersist(cred, sourceKeyID)
	if fresh == nil {
		return cred
	}
	return fresh
}

// TraeSerializeCredential 凭据结构 → 明文 JSON（回写/转发时用）
func TraeSerializeCredential(cred map[string]any) string {
	if cred == nil {
		return ""
	}
	raw, err := encodeJSON(cred)
	if err != nil {
		return ""
	}
	return string(raw)
}
