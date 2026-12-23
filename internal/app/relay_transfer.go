// 反代账号导入/导出（2026-12-23）：对齐 dsh-connect-trae/workbuddy 的 transfer 格式。
// 文件是 JSON 数组，每项一条凭据；导出为有效凭据（按密码对待），
// 导入按账号标识去重，缺令牌的记录跳过并计数。
package app

import (
	"encoding/json"
	"strings"
)

// RelayTransferAccount 传输文件里的一条账号（脱敏预览用到的字段）
type RelayTransferAccount struct {
	UID      string `json:"uid,omitempty"`
	Nickname string `json:"nickname,omitempty"`
	HasToken bool   `json:"hasToken"`
	Index    int    `json:"index"`
}

// RelayTransferExport 把库里的凭据明文投影成导出记录（保留原 JSON 便于回导）
func RelayTransferExport(protocol string, plain string) (map[string]any, bool) {
	plain = strings.TrimSpace(plain)
	if plain == "" {
		return nil, false
	}
	uid := relayTransferUID(protocol, plain)
	if uid == "" {
		return nil, false
	}
	return map[string]any{
		"access_token": plain,
		"uid":          uid,
		"protocol":     protocol,
	}, true
}

// relayTransferUID 取账号标识（导出/去重/预览共用）
func relayTransferUID(protocol, plain string) string {
	switch protocol {
	case "trae":
		if c := TraeParseCredential(plain); c != nil {
			return strings.TrimSpace(strOf(c, "userId"))
		}
	case "workbuddy":
		if c := WorkBuddyParseCredential(plain); c != nil {
			return strings.TrimSpace(c.UID)
		}
	case "qoder":
		if c := QoderParseCredential(plain); c != nil {
			return strings.TrimSpace(c.UID)
		}
	}
	return ""
}

// RelayTransferUIDOf 取账号标识（跨包调用：导入去重用）
func RelayTransferUIDOf(protocol, plain string) string {
	return relayTransferUID(protocol, plain)
}

// SaveSourceKeys 保存源的账号列表（导入场景：跨包调用已有实现）
func (a *App) SaveSourceKeys(sourceID int, keys []SourceKeyInput) error {
	return a.saveSourceKeys(sourceID, keys)
}

// RelayTransferPreview 解析导入文件并给出脱敏预览（不回明文）
func RelayTransferPreview(raw string) ([]RelayTransferAccount, string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, "导入内容为空"
	}
	var items []map[string]any
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		return nil, "导入文件不是合法的 JSON 数组"
	}
	out := make([]RelayTransferAccount, 0, len(items))
	for i, it := range items {
		token := strings.TrimSpace(strOf(it, "access_token"))
		out = append(out, RelayTransferAccount{
			Index:    i,
			UID:      strings.TrimSpace(strOf(it, "uid")),
			Nickname: strings.TrimSpace(strOf(it, "nickname")),
			HasToken: token != "",
		})
	}
	return out, ""
}

// RelayTransferParseImport 解析要真正导入的记录（返回 明文凭据 + uid）
func RelayTransferParseImport(raw string) (creds []string, uids []string, skipped int, errMsg string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil, 0, "导入内容为空"
	}
	var items []map[string]any
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		return nil, nil, 0, "导入文件不是合法的 JSON 数组"
	}
	for _, it := range items {
		token := strings.TrimSpace(strOf(it, "access_token"))
		uid := strings.TrimSpace(strOf(it, "uid"))
		if token == "" || uid == "" {
			skipped++
			continue
		}
		creds = append(creds, token)
		uids = append(uids, uid)
	}
	return creds, uids, skipped, ""
}
