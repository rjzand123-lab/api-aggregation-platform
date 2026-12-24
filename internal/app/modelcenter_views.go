// 账号→模型授权视图与用户端模型绑定只读查询（只投影白名单字段，绝不返回 key_value）。
package app

import (
	"encoding/json"
	"strings"
)

// AccountModelGrant 一个账号在「渠道 × 上游模型」上的授权摘要。
type AccountModelGrant struct {
	ChannelID     int      `json:"channel_id"`
	ChannelName   string   `json:"channel_name"`
	UpstreamModel string   `json:"upstream_model"`
	PublicModels  []string `json:"public_models"`
}

// AccountBindingsView 账号 → 模型授权视图（不含任何密钥明文）。
type AccountBindingsView struct {
	KeyID          int                 `json:"key_id"`
	ChannelID      int                 `json:"channel_id"`
	ChannelName    string              `json:"channel_name"`
	Note           string              `json:"note"`
	Enabled        bool                `json:"enabled"`
	AccountKey     string              `json:"account_key"`
	Weight         int                 `json:"weight"`
	MaxConcurrency *int                `json:"max_concurrency"`
	RPMLimit       *int                `json:"rpm_limit"`
	TPMLimit       *int                `json:"tpm_limit"`
	ExpiresAt      *string             `json:"expires_at"`
	StatusReason   string              `json:"status_reason"`
	Grants         []AccountModelGrant `json:"grants"`
}

// ProjectAccountBinding 把一条 source_keys 行投影为账号授权视图：只复制白名单字段，
// 绝不返回 key_value；NULL 限额保持 nil（不伪装成 0）。
func ProjectAccountBinding(channelID int, channelName string, key map[string]any, grants []AccountModelGrant) AccountBindingsView {
	lim := AccountLimitsFromRow(key)
	view := AccountBindingsView{
		KeyID:          intOf(key, "id"),
		ChannelID:      channelID,
		ChannelName:    channelName,
		Note:           strOf(key, "note"),
		Enabled:        intOf(key, "enabled") == 1,
		AccountKey:     strOf(key, "account_key"),
		Weight:         lim.Weight,
		MaxConcurrency: lim.MaxConcurrency,
		RPMLimit:       lim.RPMLimit,
		TPMLimit:       lim.TPMLimit,
		ExpiresAt:      lim.ExpiresAt,
		StatusReason:   lim.StatusReason,
		Grants:         grants,
	}
	if view.Grants == nil {
		view.Grants = []AccountModelGrant{}
	}
	return view
}

// BuildAccountGrants 由渠道绑定展开「上游模型 → 公共模型」授权；无绑定时回退渠道模型列表。
func BuildAccountGrants(channelID int, channelName string, bindings []ModelBinding, fallbackModels []string) []AccountModelGrant {
	byUpstream := map[string][]string{}
	order := make([]string, 0, len(bindings))
	add := func(up, pub string) {
		up = strings.TrimSpace(up)
		pub = strings.TrimSpace(pub)
		if up == "" {
			return
		}
		if _, ok := byUpstream[up]; !ok {
			byUpstream[up] = []string{}
			order = append(order, up)
		}
		if pub == "" {
			return
		}
		for _, existing := range byUpstream[up] {
			if strings.EqualFold(existing, pub) {
				return
			}
		}
		byUpstream[up] = append(byUpstream[up], pub)
	}
	for _, b := range bindings {
		if b.Status == 0 {
			continue
		}
		add(b.UpstreamModel, b.PublicModel)
	}
	if len(order) == 0 {
		for _, m := range fallbackModels {
			if strings.TrimSpace(m) == "*" {
				continue
			}
			add(m, "")
		}
	}
	out := make([]AccountModelGrant, 0, len(order))
	for _, up := range order {
		out = append(out, AccountModelGrant{
			ChannelID:     channelID,
			ChannelName:   channelName,
			UpstreamModel: up,
			PublicModels:  byUpstream[up],
		})
	}
	return out
}

// AccountBindings 账号 → 模型授权视图：渠道绑定 + source_keys 展开（不返回明文 key）。
// filterChannelID>0 时只查该渠道。
func (a *App) AccountBindings(filterChannelID int) ([]AccountBindingsView, error) {
	if a == nil || a.DB == nil {
		return nil, mcAdminErrDBUnavailable
	}
	where, args := "1=1", []any{}
	if filterChannelID > 0 {
		where, args = "id = ?", append(args, filterChannelID)
	}
	rows, err := a.DB.Query(
		"SELECT id, name, models FROM "+tableAPISources+" WHERE "+where+" ORDER BY priority ASC, id ASC", args...)
	if err != nil {
		return nil, err
	}
	out := make([]AccountBindingsView, 0)
	for _, r := range rows {
		sid := intOf(r, "id")
		name := strOf(r, "name")
		var models []string
		if raw := strings.TrimSpace(strOf(r, "models")); raw != "" {
			_ = json.Unmarshal([]byte(raw), &models)
		}
		grants := BuildAccountGrants(sid, name, a.ChannelModelBindings(sid), models)
		for _, k := range a.SourceKeysWithLimits(sid) {
			out = append(out, ProjectAccountBinding(sid, name, k, grants))
		}
	}
	return out, nil
}

// UserModelBinding 用户端只读视图：本人名下渠道的模型绑定。
type UserModelBinding struct {
	ID            int64  `json:"id"`
	ChannelID     int    `json:"channel_id"`
	ChannelName   string `json:"channel_name"`
	PublicModel   string `json:"public_model"`
	UpstreamModel string `json:"upstream_model"`
	Priority      int    `json:"priority"`
	Status        int    `json:"status"`
	MigratedFrom  string `json:"migrated_from"`
}

// UserModelBindings 只返回 userID 名下渠道（api_sources.user_id）的绑定行。
func (a *App) UserModelBindings(userID int) ([]UserModelBinding, error) {
	if a == nil || a.DB == nil {
		return nil, mcAdminErrDBUnavailable
	}
	if userID <= 0 {
		return []UserModelBinding{}, nil
	}
	rows, err := a.DB.Query(
		"SELECT b.id, b.channel_id, s.name AS channel_name, b.public_model, b.upstream_model, b.priority, b.status, b.migrated_from"+
			" FROM "+tableModelAliasBindings+" b JOIN "+tableAPISources+" s ON s.id = b.channel_id"+
			" WHERE s.user_id = ? ORDER BY s.priority ASC, s.id ASC, b.priority ASC, b.id ASC", userID)
	if err != nil {
		return nil, err
	}
	out := make([]UserModelBinding, 0, len(rows))
	for _, r := range rows {
		out = append(out, UserModelBinding{
			ID:            int64(intOf(r, "id")),
			ChannelID:     intOf(r, "channel_id"),
			ChannelName:   strOf(r, "channel_name"),
			PublicModel:   strOf(r, "public_model"),
			UpstreamModel: strOf(r, "upstream_model"),
			Priority:      intOf(r, "priority"),
			Status:        intOf(r, "status"),
			MigratedFrom:  strOf(r, "migrated_from"),
		})
	}
	return out, nil
}

// SourceKeySecret 某源现有密钥的标识、备注、原文与掩码（仅服务端保存时比对掩码用）。
type SourceKeySecret struct {
	ID    int
	Note  string
	Plain string
	Mask  string
}

// SourceKeySecrets 读取某源现有密钥并计算掩码，供管理端把回传的脱敏掩码还原为原文；
// 原文只在服务端内存中使用，调用方不得下发。返回 (结果, 中文错误文案)。
func (a *App) SourceKeySecrets(sourceID int) ([]SourceKeySecret, string) {
	if a == nil || a.DB == nil {
		return nil, "数据库不可用"
	}
	if sourceID <= 0 {
		return nil, "源 ID 无效"
	}
	rows, err := a.DB.Query(
		"SELECT id, note, key_value FROM source_keys WHERE source_id = ? ORDER BY id ASC", sourceID)
	if err != nil {
		return nil, "读取现有密钥失败"
	}
	out := make([]SourceKeySecret, 0, len(rows))
	for _, r := range rows {
		plain := a.KeyDecrypt(strOf(r, "key_value"))
		out = append(out, SourceKeySecret{
			ID: intOf(r, "id"), Note: strOf(r, "note"),
			Plain: plain, Mask: ContribKeyMask(plain),
		})
	}
	return out, ""
}
