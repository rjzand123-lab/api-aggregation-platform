// 会话绑定提交侧的审计元数据填充：Redis 绑定（权威）与 session_bindings（审计）共用同一份来源。
// 只读渠道/账号/模型信息，失败一律降级为空，不阻断成功路径。
package app

import (
	"strings"
	"time"
)

// sessionRouteMeta 提交时写入 SessionRoute 的扩展字段（零值 = 未采集）
type sessionRouteMeta struct {
	SessionID            string
	Source               string
	ProviderID           int
	AccountKey           string
	UpstreamModel        string
	PublicModel          string
	CapabilitySnapshotID int64
	ExpiresAt            int64
}

// applySessionRouteMeta 把审计元数据写到绑定对象上（空值不覆盖已有值）
func applySessionRouteMeta(r *SessionRoute, meta sessionRouteMeta) {
	if r == nil {
		return
	}
	if meta.SessionID != "" {
		r.SessionID = meta.SessionID
	}
	if meta.Source != "" {
		r.Source = meta.Source
	}
	if meta.ProviderID > 0 {
		r.ProviderID = meta.ProviderID
	}
	if meta.AccountKey != "" {
		r.AccountKey = meta.AccountKey
	}
	if meta.UpstreamModel != "" {
		r.UpstreamModel = meta.UpstreamModel
	}
	if meta.PublicModel != "" {
		r.PublicModel = meta.PublicModel
	}
	if meta.CapabilitySnapshotID > 0 {
		r.CapabilitySnapshotID = meta.CapabilitySnapshotID
	}
	if meta.ExpiresAt > 0 {
		r.ExpiresAt = meta.ExpiresAt
	}
}

// sessionRouteMetaOf 采集提交时的审计元数据；最小 App（无 L1/DB）或查库失败只返回降级会话 ID。
func (a *App) sessionRouteMetaOf(clientKeyID int, fingerprint string, prev *SessionRoute,
	sourceID, keyID int, model string, ttl int, sessionID, sessionSource string) sessionRouteMeta {

	now := a.Now()
	meta := sessionRouteMeta{PublicModel: strings.TrimSpace(model)}
	if ttl > 0 {
		meta.ExpiresAt = now.Unix() + int64(ttl)
	}
	// 会话 ID：本次显式/平台生成的优先；否则沿用上一代绑定；否则按降级规则标记（不读 messages）。
	if sid := strings.TrimSpace(sessionID); sid != "" {
		meta.SessionID, meta.Source = sid, sessionSource
	}
	if meta.SessionID == "" && prev != nil && strings.TrimSpace(prev.SessionID) != "" {
		meta.SessionID, meta.Source = prev.SessionID, prev.Source
	}
	if meta.SessionID == "" && clientKeyID > 0 && fingerprint != "" {
		if id, src := a.NormalizeSessionIDFor("", nil, nil, clientKeyID, fingerprint); id != "" {
			meta.SessionID, meta.Source = id, src
		}
	}
	if a == nil || a.l1 == nil || a.DB == nil || sourceID <= 0 {
		return meta
	}
	src := a.SourceByID(sourceID)
	if src == nil {
		return meta
	}
	meta.ProviderID = intOf(src, "provider_id")
	if sk := findKeyByID(a.SourceKeysEnabled(sourceID), keyID); sk != nil {
		meta.AccountKey = keyAccountKey(sk)
	}
	id := a.ResolveModelIdentityFor(src, model)
	meta.UpstreamModel = id.UpstreamModelNameOf()
	meta.CapabilitySnapshotID = a.SnapshotForIdentity(sourceID, id)
	return meta
}

// upsertBindingAudit 成功后写审计行（失败仅日志，Redis 才是权威）。
func (a *App) upsertBindingAudit(clientKeyID int, userID int, prev *SessionRoute,
	next *SessionRoute, reason string) {

	if a == nil || next == nil || strings.TrimSpace(next.SessionID) == "" {
		return
	}
	expires := a.Now().Add(time.Duration(sessionBindTTL) * time.Second)
	row := SessionBindingRecord{
		SessionID:            next.SessionID,
		ClientKeyID:          clientKeyID,
		UserID:               userID,
		ChannelID:            next.SourceID,
		ProviderID:           next.ProviderID,
		AccountID:            next.KeyID,
		AccountKey:           next.AccountKey,
		UpstreamModel:        next.UpstreamModel,
		PublicModel:          next.PublicModel,
		CapabilitySnapshotID: next.CapabilitySnapshotID,
		LastUsedAt:           a.Now(),
		ExpiresAt:            expires,
		BindGeneration:       next.Generation,
		InvalidatedReason:    reasonForOldRow(prev, next, reason),
	}
	a.UpsertSessionBinding(row)
}

// reasonForOldRow 组合变化时旧行失效原因；同组合为空（不失效旧行）。
func reasonForOldRow(prev, next *SessionRoute, reason string) string {
	if prev.Valid() && (prev.SourceID != next.SourceID || prev.KeyID != next.KeyID) {
		return reason
	}
	return ""
}
