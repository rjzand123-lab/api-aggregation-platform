// Trae 凭据解析 + 按需续期（protocol=trae 的单一入口）。
//
// 详细决策记录已移入知识库与提交说明。
package app

// TraeResolveCredential 解析凭据，必要时续期并回写
//
// 详细决策记录已移入知识库与提交说明。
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

