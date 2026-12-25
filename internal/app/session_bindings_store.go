// session_bindings 审计表读写：Redis 仍是权威存储，本表只做审计/查询，写失败不阻断请求。
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"log"
	"strings"
	"time"
)

const (
	sessionBindingsTable       = "session_bindings"
	sessionBindingDefaultLimit = 50
	sessionBindingMaxLimit     = 200
	sessionBindingHistoryLimit = 100
	sessionBindingCols         = "`id`,`session_id`,`client_key_id`,`user_id`,`channel_id`,`provider_id`,`account_id`," +
		"`account_key`,`upstream_model`,`public_model`,`capability_snapshot_id`,`created_at`,`last_used_at`," +
		"`expires_at`,`bind_generation`,`invalidated_reason`,`is_active`"
)

// SessionBindingRecord session_bindings 表的一行（§4.2.3）。
type SessionBindingRecord struct {
	SessionID            string
	ClientKeyID          int
	UserID               int
	ChannelID            int
	ProviderID           int
	AccountID            int
	AccountKey           string
	UpstreamModel        string
	PublicModel          string
	CapabilitySnapshotID int64
	CreatedAt            time.Time
	LastUsedAt           time.Time
	ExpiresAt            time.Time
	BindGeneration       int64
	InvalidatedReason    string
}

// sessionBindingsReady 表就绪才写：表不存在或 DB 不可用安全忽略。
func (a *App) sessionBindingsReady() bool {
	if a == nil || a.DB == nil {
		return false
	}
	return a.tableExists(sessionBindingsTable)
}

// UpsertSessionBinding 写入/更新会话绑定审计行。
//
// 同一会话活跃行组合未变 → 更新；组合变化 → 旧行置失效并写迁移原因，再插新行（保留历史）。
func (a *App) UpsertSessionBinding(row SessionBindingRecord) {
	if !a.sessionBindingsReady() {
		return
	}
	row.SessionID = strings.TrimSpace(row.SessionID)
	if row.SessionID == "" {
		return
	}
	now := row.LastUsedAt
	if now.IsZero() {
		now = a.Now()
	}
	row.LastUsedAt = now
	if row.BindGeneration <= 0 {
		row.BindGeneration = 1
	}
	activeID, oldChannel, oldAccount := 0, 0, 0
	if r, err := a.DB.QueryRow(
		"SELECT `id`,`channel_id`,`account_id` FROM `"+sessionBindingsTable+
			"` WHERE `session_id` = ? AND `is_active` = 1 ORDER BY `id` DESC LIMIT 1", row.SessionID); err == nil {
		activeID, oldChannel, oldAccount = intOf(r, "id"), intOf(r, "channel_id"), intOf(r, "account_id")
	}
	if activeID > 0 && oldChannel == row.ChannelID && oldAccount == row.AccountID {
		_, _, err := a.DB.Exec(
			"UPDATE `"+sessionBindingsTable+"` SET `client_key_id`=?,`user_id`=?,`provider_id`=?,"+
				"`account_key`=?,`upstream_model`=?,`public_model`=?,`capability_snapshot_id`=?,"+
				"`last_used_at`=?,`expires_at`=?,`bind_generation`=? WHERE `id`=?",
			nullablePositiveInt(row.ClientKeyID), nullablePositiveInt(row.UserID),
			nullablePositiveInt(row.ProviderID), row.AccountKey, row.UpstreamModel, row.PublicModel,
			nullablePositiveInt64(row.CapabilitySnapshotID), sessionTimeSQL(now),
			sessionTimeSQL(row.ExpiresAt), row.BindGeneration, activeID)
		if err != nil {
			log.Printf("会话审计: 更新绑定失败 session=%s err=%v", TruncRunes(row.SessionID, 16), err)
		}
		return
	}
	if activeID > 0 {
		reason := row.InvalidatedReason
		if reason == "" {
			reason = "migrated"
		}
		if _, _, err := a.DB.Exec(
			"UPDATE `"+sessionBindingsTable+"` SET `is_active`=0,`invalidated_reason`=?,`last_used_at`=? WHERE `id`=?",
			reason, sessionTimeSQL(now), activeID); err != nil {
			log.Printf("会话审计: 失效旧绑定失败 session=%s err=%v", TruncRunes(row.SessionID, 16), err)
		}
	}
	created := row.CreatedAt
	if created.IsZero() {
		created = now
	}
	_, _, err := a.DB.Exec(
		"INSERT INTO `"+sessionBindingsTable+"` (`session_id`,`client_key_id`,`user_id`,`channel_id`,"+
			"`provider_id`,`account_id`,`account_key`,`upstream_model`,`public_model`,`capability_snapshot_id`,"+
			"`created_at`,`last_used_at`,`expires_at`,`bind_generation`,`invalidated_reason`,`is_active`) "+
			"VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,1)",
		row.SessionID, nullablePositiveInt(row.ClientKeyID), nullablePositiveInt(row.UserID),
		nullablePositiveInt(row.ChannelID), nullablePositiveInt(row.ProviderID),
		nullablePositiveInt(row.AccountID), row.AccountKey, row.UpstreamModel, row.PublicModel,
		nullablePositiveInt64(row.CapabilitySnapshotID), sessionTimeSQL(created), sessionTimeSQL(now),
		sessionTimeSQL(row.ExpiresAt), row.BindGeneration, "")
	if err != nil {
		log.Printf("会话审计: 写入绑定失败 session=%s err=%v", TruncRunes(row.SessionID, 16), err)
	}
}

// InvalidateSessionBinding 标记会话活跃绑定失效并记录原因（无活跃行时静默忽略）。
func (a *App) InvalidateSessionBinding(sessionID, reason string) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" || !a.sessionBindingsReady() {
		return
	}
	if reason == "" {
		reason = "invalidated"
	}
	if _, _, err := a.DB.Exec(
		"UPDATE `"+sessionBindingsTable+"` SET `is_active`=0,`invalidated_reason`=? WHERE `session_id`=? AND `is_active`=1",
		reason, sessionID); err != nil {
		log.Printf("会话审计: 标记失效失败 session=%s err=%v", TruncRunes(sessionID, 16), err)
	}
}

// ListSessionBindings 管理端查询（限制条数、白名单列脱敏无凭据）。
func (a *App) ListSessionBindings(filter map[string]any) []map[string]any {
	if !a.sessionBindingsReady() {
		return nil
	}
	where := []string{"1=1"}
	args := []any{}
	if v := bindingFilterStr(filter, "session_id"); v != "" {
		where = append(where, "`session_id` = ?")
		args = append(args, v)
	}
	if v := bindingFilterInt(filter, "client_key_id"); v > 0 {
		where = append(where, "`client_key_id` = ?")
		args = append(args, v)
	}
	if v := bindingFilterInt(filter, "channel_id"); v > 0 {
		where = append(where, "`channel_id` = ?")
		args = append(args, v)
	}
	if v, ok := bindingFilterBool(filter, "is_active"); ok {
		where = append(where, "`is_active` = ?")
		args = append(args, boolToInt(v))
	}
	limit := bindingFilterInt(filter, "limit")
	if limit <= 0 {
		limit = sessionBindingDefaultLimit
	}
	if limit > sessionBindingMaxLimit {
		limit = sessionBindingMaxLimit
	}
	rows, err := a.DB.Query(
		"SELECT "+sessionBindingCols+" FROM `"+sessionBindingsTable+"` WHERE "+strings.Join(where, " AND ")+
			" ORDER BY `id` DESC LIMIT "+Itoa(limit), args...)
	if err != nil {
		return nil
	}
	return sanitizeSessionBindingRows(rows)
}

// SessionBindingHistory 某会话全部绑定历史（含失效/迁移记录），按时间倒序。
func (a *App) SessionBindingHistory(sessionID string) []map[string]any {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" || !a.sessionBindingsReady() {
		return nil
	}
	rows, err := a.DB.Query(
		"SELECT "+sessionBindingCols+" FROM `"+sessionBindingsTable+"` WHERE `session_id` = ?"+
			" ORDER BY `id` DESC LIMIT "+Itoa(sessionBindingHistoryLimit), sessionID)
	if err != nil {
		return nil
	}
	return sanitizeSessionBindingRows(rows)
}
