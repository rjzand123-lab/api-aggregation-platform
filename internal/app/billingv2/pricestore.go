// 价格域 PriceStore 的 MySQL 实现（price_versions / price_rules_v2 / price_snapshots，DDL 见
// internal/app/migrate_billingv2_price.go）。语义与 pricing_test.go 的 memPriceStore 一致：
// 版本按 (scope, version) 唯一；同一 scope 同时最多一个 active；ActivateVersion 只接受 draft，
// RetireVersion 只接受 active；快照按 request_id 唯一，已存在时 InsertSnapshot 返回首次落库那份（不改写）。
// 详见 ADR 0006 §3。
package billingv2

import "errors"

// SQLStore 价格域存储：*Store（mydb 连接池）同时满足 PriceStore。
var _ PriceStore = (*Store)(nil)

const versionCols = "id, scope, version, status, effective_from, created_by, created_at"

func versionFromRow(m map[string]any) *PriceVersion {
	return &PriceVersion{
		ID:            valInt(m, "id"),
		Scope:         valStr(m, "scope"),
		Version:       int(valInt(m, "version")),
		Status:        valStr(m, "status"),
		EffectiveFrom: valInt(m, "effective_from"),
		CreatedBy:     valStr(m, "created_by"),
		CreatedAt:     valInt(m, "created_at"),
	}
}

const ruleCols = "id, version_id, source_id, model, alias_model, resource_pool, currency, " +
	"input_microusd, output_microusd, cache_read_microusd, cache_write_microusd, " +
	"image_per_unit, audio_per_sec, video_per_sec, min_charge, free_quota, " +
	"peak_input_microusd, peak_output_microusd, peak_cache_read_microusd, peak_cache_write_microusd, " +
	"offpeak_input_microusd, offpeak_output_microusd, offpeak_cache_read_microusd, offpeak_cache_write_microusd, " +
	"tier_factors_json, note, created_at"

func ruleFromRow(m map[string]any) *PriceRuleV2 {
	return &PriceRuleV2{
		ID:               valInt(m, "id"),
		VersionID:        valInt(m, "version_id"),
		SourceID:         valInt(m, "source_id"),
		Model:            valStr(m, "model"),
		AliasModel:       valStr(m, "alias_model"),
		ResourcePool:     valStr(m, "resource_pool"),
		Currency:         valStr(m, "currency"),
		Input:            valInt(m, "input_microusd"),
		Output:           valInt(m, "output_microusd"),
		CacheRead:        valInt(m, "cache_read_microusd"),
		CacheWrite:       valInt(m, "cache_write_microusd"),
		ImagePerUnit:     valInt(m, "image_per_unit"),
		AudioPerSec:      valInt(m, "audio_per_sec"),
		VideoPerSec:      valInt(m, "video_per_sec"),
		MinCharge:        valInt(m, "min_charge"),
		FreeQuota:        valInt(m, "free_quota"),
		PeakInput:        valInt(m, "peak_input_microusd"),
		PeakOutput:       valInt(m, "peak_output_microusd"),
		PeakCacheRead:    valInt(m, "peak_cache_read_microusd"),
		PeakCacheWrite:   valInt(m, "peak_cache_write_microusd"),
		OffpeakInput:     valInt(m, "offpeak_input_microusd"),
		OffpeakOutput:    valInt(m, "offpeak_output_microusd"),
		OffpeakCacheRead: valInt(m, "offpeak_cache_read_microusd"),
		OffpeakCacheWr:   valInt(m, "offpeak_cache_write_microusd"),
		TierFactorsJSON:  valStr(m, "tier_factors_json"),
		Note:             valStr(m, "note"),
		CreatedAt:        valInt(m, "created_at"),
	}
}

const snapshotCols = "id, request_id, request_log_id, version_id, source_id, model, pool, " +
	"rules_json, factors_json, computed_cost_u, cost_json, created_at"

func snapshotFromRow(m map[string]any) *PriceSnapshotRecord {
	return &PriceSnapshotRecord{
		ID:            valInt(m, "id"),
		RequestID:     valStr(m, "request_id"),
		RequestLogID:  valInt(m, "request_log_id"),
		VersionID:     valInt(m, "version_id"),
		SourceID:      valInt(m, "source_id"),
		Model:         valStr(m, "model"),
		Pool:          valStr(m, "pool"),
		RulesJSON:     valStr(m, "rules_json"),
		FactorsJSON:   valStr(m, "factors_json"),
		ComputedCostU: valInt(m, "computed_cost_u"),
		CostJSON:      valStr(m, "cost_json"),
		CreatedAt:     valInt(m, "created_at"),
	}
}

func (s *Store) priceDB() (DB, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("billingv2: store 未初始化")
	}
	return s.db, nil
}

// sourceParam 源 id：0 写 NULL（全局规则）
func sourceParam(sourceID int64) any {
	if sourceID <= 0 {
		return nil
	}
	return sourceID
}

func isUniqueErr(err error) bool {
	return isDupKeyErr(err)
}

// EnsureVersion 确保版本存在：已存在返回已有行（created=false），否则插入 draft。
func (s *Store) EnsureVersion(v *PriceVersion) (*PriceVersion, bool, error) {
	db, err := s.priceDB()
	if err != nil {
		return nil, false, err
	}
	if v == nil {
		return nil, false, ErrInvalid
	}
	if err := validateScope(v.Scope); err != nil {
		return nil, false, err
	}
	if v.Version <= 0 {
		return nil, false, ErrInvalid
	}
	status := v.Status
	if status == "" {
		status = PriceDraft
	}
	if !IsValidPriceStatus(status) {
		return nil, false, ErrInvalid
	}
	createdAt := v.CreatedAt
	if createdAt == 0 {
		createdAt = s.nowUnix()
	}
	rows, err := db.Query("SELECT "+versionCols+" FROM price_versions WHERE scope = ? AND version = ? LIMIT 1",
		v.Scope, v.Version)
	if err != nil {
		return nil, false, err
	}
	if len(rows) > 0 {
		return versionFromRow(rows[0]), false, nil
	}
	_, _, err = db.Exec(
		"INSERT INTO price_versions (scope, version, status, effective_from, created_by, created_at) VALUES (?,?,?,?,?,?)",
		v.Scope, v.Version, status, v.EffectiveFrom, v.CreatedBy, createdAt)
	if err != nil {
		if isUniqueErr(err) {
			// 并发竞态：另一连接先插入，按「已存在」返回
			rows2, qerr := db.Query("SELECT "+versionCols+" FROM price_versions WHERE scope = ? AND version = ? LIMIT 1",
				v.Scope, v.Version)
			if qerr != nil {
				return nil, false, qerr
			}
			if len(rows2) > 0 {
				return versionFromRow(rows2[0]), false, nil
			}
		}
		return nil, false, err
	}
	rows, err = db.Query("SELECT "+versionCols+" FROM price_versions WHERE scope = ? AND version = ? LIMIT 1",
		v.Scope, v.Version)
	if err != nil {
		return nil, false, err
	}
	if len(rows) == 0 {
		return nil, false, ErrNotFound
	}
	return versionFromRow(rows[0]), true, nil
}

// GetVersion 按 id 取版本
func (s *Store) GetVersion(id int64) (*PriceVersion, error) {
	db, err := s.priceDB()
	if err != nil {
		return nil, err
	}
	rows, err := db.Query("SELECT "+versionCols+" FROM price_versions WHERE id = ? LIMIT 1", id)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrNotFound
	}
	return versionFromRow(rows[0]), nil
}

// ListVersions 列某 scope 全部版本（version 降序；scope 空 = 全部）
func (s *Store) ListVersions(scope string) ([]*PriceVersion, error) {
	db, err := s.priceDB()
	if err != nil {
		return nil, err
	}
	var rows []map[string]any
	if scope == "" {
		rows, err = db.Query("SELECT " + versionCols + " FROM price_versions ORDER BY scope ASC, version DESC")
	} else {
		rows, err = db.Query("SELECT "+versionCols+" FROM price_versions WHERE scope = ? ORDER BY version DESC", scope)
	}
	if err != nil {
		return nil, err
	}
	out := make([]*PriceVersion, 0, len(rows))
	for _, r := range rows {
		out = append(out, versionFromRow(r))
	}
	return out, nil
}

// ListActiveVersions 该 scope 在 at 时刻已生效（effective_from <= at）的 active 版本
//
// 生效时间边界是「含」：effective_from == at 即生效。按 effective_from 升序返回。
func (s *Store) ListActiveVersions(scope string, at int64) ([]*PriceVersion, error) {
	db, err := s.priceDB()
	if err != nil {
		return nil, err
	}
	rows, err := db.Query("SELECT "+versionCols+
		" FROM price_versions WHERE scope = ? AND status = ? AND effective_from <= ? ORDER BY effective_from ASC, version ASC",
		scope, PriceActive, at)
	if err != nil {
		return nil, err
	}
	out := make([]*PriceVersion, 0, len(rows))
	for _, r := range rows {
		out = append(out, versionFromRow(r))
	}
	return out, nil
}

// ActivateVersion draft → active（同 scope 其它 active 置 retired）；非 draft 返回 ErrConflict。
func (s *Store) ActivateVersion(id int64) (*PriceVersion, error) {
	db, err := s.priceDB()
	if err != nil {
		return nil, err
	}
	var out *PriceVersion
	err = db.Tx(func(tx Tx) error {
		cur, err := s.versionByIDTx(tx, id)
		if err != nil {
			return err
		}
		if cur.Status != PriceDraft {
			return ErrConflict
		}
		if _, _, err := tx.Exec(
			"UPDATE price_versions SET status = ? WHERE scope = ? AND status = ? AND id <> ?",
			PriceRetired, cur.Scope, PriceActive, cur.ID); err != nil {
			return err
		}
		if _, _, err := tx.Exec("UPDATE price_versions SET status = ? WHERE id = ?", PriceActive, cur.ID); err != nil {
			return err
		}
		v, err := s.versionByIDTx(tx, id)
		if err != nil {
			return err
		}
		out = v
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// RetireVersion active → retired（不可逆）；非 active 返回 ErrConflict。
func (s *Store) RetireVersion(id int64) (*PriceVersion, error) {
	db, err := s.priceDB()
	if err != nil {
		return nil, err
	}
	var out *PriceVersion
	err = db.Tx(func(tx Tx) error {
		cur, err := s.versionByIDTx(tx, id)
		if err != nil {
			return err
		}
		if cur.Status != PriceActive {
			return ErrConflict
		}
		if _, _, err := tx.Exec("UPDATE price_versions SET status = ? WHERE id = ?", PriceRetired, cur.ID); err != nil {
			return err
		}
		v, err := s.versionByIDTx(tx, id)
		if err != nil {
			return err
		}
		out = v
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) versionByIDTx(tx Tx, id int64) (*PriceVersion, error) {
	row, err := tx.QueryRow("SELECT "+versionCols+" FROM price_versions WHERE id = ?", id)
	if err != nil {
		if fuzzyNoRows(err) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return versionFromRow(row), nil
}

// InsertRule 在版本下插入一条规则
func (s *Store) InsertRule(r *PriceRuleV2) (*PriceRuleV2, error) {
	db, err := s.priceDB()
	if err != nil {
		return nil, err
	}
	if r == nil {
		return nil, ErrInvalid
	}
	if r.CreatedAt == 0 {
		r.CreatedAt = s.nowUnix()
	}
	if r.Currency == "" {
		r.Currency = "CNY"
	}
	_, lastID, err := db.Exec(
		"INSERT INTO price_rules_v2 (version_id, source_id, model, alias_model, resource_pool, currency, "+
			"input_microusd, output_microusd, cache_read_microusd, cache_write_microusd, "+
			"image_per_unit, audio_per_sec, video_per_sec, min_charge, free_quota, "+
			"peak_input_microusd, peak_output_microusd, peak_cache_read_microusd, peak_cache_write_microusd, "+
			"offpeak_input_microusd, offpeak_output_microusd, offpeak_cache_read_microusd, offpeak_cache_write_microusd, "+
			"tier_factors_json, note, created_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
		r.VersionID, sourceParam(r.SourceID), r.Model, r.AliasModel, r.ResourcePool, r.Currency,
		r.Input, r.Output, r.CacheRead, r.CacheWrite,
		r.ImagePerUnit, r.AudioPerSec, r.VideoPerSec, r.MinCharge, r.FreeQuota,
		r.PeakInput, r.PeakOutput, r.PeakCacheRead, r.PeakCacheWrite,
		r.OffpeakInput, r.OffpeakOutput, r.OffpeakCacheRead, r.OffpeakCacheWr,
		r.TierFactorsJSON, r.Note, r.CreatedAt)
	if err != nil {
		return nil, err
	}
	out := *r
	if lastID > 0 {
		out.ID = lastID
	}
	return &out, nil
}

// UpdateRule 按 id 更新规则（版本内改价；历史快照不受影响，快照存的是整份拷贝）
func (s *Store) UpdateRule(r *PriceRuleV2) (*PriceRuleV2, error) {
	db, err := s.priceDB()
	if err != nil {
		return nil, err
	}
	if r == nil || r.ID <= 0 {
		return nil, ErrInvalid
	}
	affected, _, err := db.Exec(
		"UPDATE price_rules_v2 SET model = ?, alias_model = ?, resource_pool = ?, currency = ?, "+
			"input_microusd = ?, output_microusd = ?, cache_read_microusd = ?, cache_write_microusd = ?, "+
			"image_per_unit = ?, audio_per_sec = ?, video_per_sec = ?, min_charge = ?, free_quota = ?, "+
			"peak_input_microusd = ?, peak_output_microusd = ?, peak_cache_read_microusd = ?, peak_cache_write_microusd = ?, "+
			"offpeak_input_microusd = ?, offpeak_output_microusd = ?, offpeak_cache_read_microusd = ?, offpeak_cache_write_microusd = ?, "+
			"tier_factors_json = ?, note = ? WHERE id = ?",
		r.Model, r.AliasModel, r.ResourcePool, r.Currency,
		r.Input, r.Output, r.CacheRead, r.CacheWrite,
		r.ImagePerUnit, r.AudioPerSec, r.VideoPerSec, r.MinCharge, r.FreeQuota,
		r.PeakInput, r.PeakOutput, r.PeakCacheRead, r.PeakCacheWrite,
		r.OffpeakInput, r.OffpeakOutput, r.OffpeakCacheRead, r.OffpeakCacheWr,
		r.TierFactorsJSON, r.Note, r.ID)
	if err != nil {
		return nil, err
	}
	if affected == 0 {
		return nil, ErrNotFound
	}
	rows, err := db.Query("SELECT "+ruleCols+" FROM price_rules_v2 WHERE id = ?", r.ID)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrNotFound
	}
	return ruleFromRow(rows[0]), nil
}

// ListRules 列出版本下全部规则（id 升序）
func (s *Store) ListRules(versionID int64) ([]*PriceRuleV2, error) {
	db, err := s.priceDB()
	if err != nil {
		return nil, err
	}
	rows, err := db.Query("SELECT "+ruleCols+" FROM price_rules_v2 WHERE version_id = ? ORDER BY id ASC", versionID)
	if err != nil {
		return nil, err
	}
	out := make([]*PriceRuleV2, 0, len(rows))
	for _, r := range rows {
		out = append(out, ruleFromRow(r))
	}
	return out, nil
}

// InsertSnapshot 写入快照：request_id 已存在时返回首次落库那份（created=false）。
func (s *Store) InsertSnapshot(snap *PriceSnapshotRecord) (*PriceSnapshotRecord, bool, error) {
	db, err := s.priceDB()
	if err != nil {
		return nil, false, err
	}
	if snap == nil || snap.RequestID == "" {
		return nil, false, ErrInvalid
	}
	if snap.CreatedAt == 0 {
		snap.CreatedAt = s.nowUnix()
	}
	rows, err := db.Query("SELECT "+snapshotCols+" FROM price_snapshots WHERE request_id = ? LIMIT 1", snap.RequestID)
	if err != nil {
		return nil, false, err
	}
	if len(rows) > 0 {
		return snapshotFromRow(rows[0]), false, nil
	}
	_, _, err = db.Exec(
		"INSERT INTO price_snapshots (request_id, request_log_id, version_id, source_id, model, pool, "+
			"rules_json, factors_json, computed_cost_u, cost_json, created_at) VALUES (?,?,?,?,?,?,?,?,?,?,?)",
		snap.RequestID, snap.RequestLogID, snap.VersionID, snap.SourceID, snap.Model, snap.Pool,
		snap.RulesJSON, snap.FactorsJSON, snap.ComputedCostU, snap.CostJSON, snap.CreatedAt)
	if err != nil {
		if isUniqueErr(err) {
			rows2, qerr := db.Query("SELECT "+snapshotCols+" FROM price_snapshots WHERE request_id = ? LIMIT 1", snap.RequestID)
			if qerr != nil {
				return nil, false, qerr
			}
			if len(rows2) > 0 {
				return snapshotFromRow(rows2[0]), false, nil
			}
		}
		return nil, false, err
	}
	rows, err = db.Query("SELECT "+snapshotCols+" FROM price_snapshots WHERE request_id = ? LIMIT 1", snap.RequestID)
	if err != nil {
		return nil, false, err
	}
	if len(rows) == 0 {
		return nil, false, ErrNotFound
	}
	return snapshotFromRow(rows[0]), true, nil
}

// GetSnapshot 按 request_id 取快照（不存在 ErrNotFound）。
func (s *Store) GetSnapshot(requestID string) (*PriceSnapshotRecord, error) {
	db, err := s.priceDB()
	if err != nil {
		return nil, err
	}
	rows, err := db.Query("SELECT "+snapshotCols+" FROM price_snapshots WHERE request_id = ? LIMIT 1", requestID)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrNotFound
	}
	return snapshotFromRow(rows[0]), nil
}
