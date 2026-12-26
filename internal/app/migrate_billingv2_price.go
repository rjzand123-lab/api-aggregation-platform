// 阶段 6 价格域三张表（price_versions / price_rules_v2 / price_snapshots）建表与价格 v1 种子（p6 §3.2、§6.2 任务 6.2）。
// DDL 依据 p6 §3.2「价格域」，全部 IF NOT EXISTS 幂等；由 migrate.go 的 RunMigrations 以 typeof schemaMigrationP6PriceTables 挂接。
package app

import "strconv"

// schemaMigrationP6PriceTables 阶段 6 价格域新表（3 张）
var schemaMigrationP6PriceTables = []string{
	`CREATE TABLE IF NOT EXISTS ` + "`price_versions`" + ` (
  ` + "`id`" + ` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  ` + "`scope`" + ` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '作用域：platform|source|pool|user_tier',
  ` + "`version`" + ` int(11) NOT NULL COMMENT '版本号（同 scope 递增，单调不回头）',
  ` + "`status`" + ` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT 'draft' COMMENT 'draft|active|retired',
  ` + "`effective_from`" + ` bigint(20) NOT NULL DEFAULT '0' COMMENT '生效时刻（unix 秒，含）；此时刻起新请求命中该版本',
  ` + "`created_by`" + ` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '',
  ` + "`created_at`" + ` bigint(20) NOT NULL DEFAULT '0' COMMENT '创建时刻（unix 秒）',
  PRIMARY KEY (` + "`id`" + `),
  UNIQUE KEY ` + "`uk_scope_version`" + ` (` + "`scope`" + `,` + "`version`" + `),
  KEY ` + "`idx_scope_status`" + ` (` + "`scope`" + `,` + "`status`" + `)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='价格版本（draft→active→retired，版本不可变）'`,

	`CREATE TABLE IF NOT EXISTS ` + "`price_rules_v2`" + ` (
  ` + "`id`" + ` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  ` + "`version_id`" + ` bigint(20) unsigned NOT NULL COMMENT 'price_versions.id',
  ` + "`source_id`" + ` bigint(20) unsigned DEFAULT NULL COMMENT '所属源（NULL=全局）',
  ` + "`model`" + ` varchar(191) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '*' COMMENT '模型名；*=通配',
  ` + "`alias_model`" + ` varchar(191) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT 'canon 归并名',
  ` + "`resource_pool`" + ` varchar(32) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '资源池 code；空=不限',
  ` + "`currency`" + ` varchar(8) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT 'CNY',
  ` + "`input_microusd`" + ` bigint(20) NOT NULL DEFAULT '0' COMMENT '输入单价 µ 元/百万 token',
  ` + "`output_microusd`" + ` bigint(20) NOT NULL DEFAULT '0' COMMENT '输出单价 µ 元/百万 token',
  ` + "`cache_read_microusd`" + ` bigint(20) NOT NULL DEFAULT '0' COMMENT '缓存命中输入单价 µ 元/百万 token',
  ` + "`cache_write_microusd`" + ` bigint(20) NOT NULL DEFAULT '0' COMMENT '缓存写入单价 µ 元/百万 token',
  ` + "`image_per_unit`" + ` bigint(20) NOT NULL DEFAULT '0' COMMENT '图片单价 µ 元/张',
  ` + "`audio_per_sec`" + ` bigint(20) NOT NULL DEFAULT '0' COMMENT '音频单价 µ 元/秒',
  ` + "`video_per_sec`" + ` bigint(20) NOT NULL DEFAULT '0' COMMENT '视频单价 µ 元/秒',
  ` + "`min_charge`" + ` bigint(20) NOT NULL DEFAULT '0' COMMENT '最低消费 µ 元（仅非免费模型生效）',
  ` + "`free_quota`" + ` bigint(20) NOT NULL DEFAULT '0' COMMENT '免费额度阈值/标记（0=无）',
  ` + "`peak_input_microusd`" + ` bigint(20) NOT NULL DEFAULT '0' COMMENT '高峰输入单价 µ 元/百万 token（0=回落 input）',
  ` + "`peak_output_microusd`" + ` bigint(20) NOT NULL DEFAULT '0',
  ` + "`peak_cache_read_microusd`" + ` bigint(20) NOT NULL DEFAULT '0',
  ` + "`peak_cache_write_microusd`" + ` bigint(20) NOT NULL DEFAULT '0',
  ` + "`offpeak_input_microusd`" + ` bigint(20) NOT NULL DEFAULT '0' COMMENT '空闲输入单价（0=回落 input）',
  ` + "`offpeak_output_microusd`" + ` bigint(20) NOT NULL DEFAULT '0',
  ` + "`offpeak_cache_read_microusd`" + ` bigint(20) NOT NULL DEFAULT '0',
  ` + "`offpeak_cache_write_microusd`" + ` bigint(20) NOT NULL DEFAULT '0',
  ` + "`tier_factors_json`" + ` text COLLATE utf8mb4_unicode_ci COMMENT '按等级倍率覆盖 JSON（{"0":1.0,...}）',
  ` + "`note`" + ` varchar(255) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '',
  ` + "`created_at`" + ` bigint(20) NOT NULL DEFAULT '0' COMMENT '创建时刻（unix 秒）',
  PRIMARY KEY (` + "`id`" + `),
  KEY ` + "`idx_version_source_model`" + ` (` + "`version_id`" + `,` + "`source_id`" + `,` + "`model`" + `),
  KEY ` + "`idx_version`" + ` (` + "`version_id`" + `)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='价格规则（属于某价格版本，版本内可改）'`,

	`CREATE TABLE IF NOT EXISTS ` + "`price_snapshots`" + ` (
  ` + "`id`" + ` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  ` + "`request_id`" + ` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '请求 ID（唯一）',
  ` + "`request_log_id`" + ` bigint(20) unsigned NOT NULL DEFAULT '0',
  ` + "`version_id`" + ` bigint(20) unsigned NOT NULL COMMENT 'price_versions.id（命中的版本）',
  ` + "`source_id`" + ` bigint(20) unsigned NOT NULL DEFAULT '0',
  ` + "`model`" + ` varchar(191) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '',
  ` + "`pool`" + ` varchar(32) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '',
  ` + "`rules_json`" + ` longtext COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '命中的规则整份（快照冻结）',
  ` + "`factors_json`" + ` longtext COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '等级/跨档/池/套餐/自有账号/节假日系数',
  ` + "`computed_cost_u`" + ` bigint(20) NOT NULL DEFAULT '0' COMMENT '计算金额 µ 元',
  ` + "`cost_json`" + ` longtext COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '分项金额（input/output/cache/image/audio/video/file）',
  ` + "`created_at`" + ` bigint(20) NOT NULL DEFAULT '0' COMMENT '创建时刻（unix 秒）',
  PRIMARY KEY (` + "`id`" + `),
  UNIQUE KEY ` + "`uk_request_id`" + ` (` + "`request_id`" + `),
  KEY ` + "`idx_version`" + ` (` + "`version_id`" + `),
  KEY ` + "`idx_created`" + ` (` + "`created_at`" + `)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='价格快照（每请求一份，写入后不可改）'`,
}

func init() {
	// 同 migrate_billingv2_ledger.go：价格域 3 张表登记到全局迁移清单，
	// RunMigrations 逐个 CREATE TABLE IF NOT EXISTS（幂等）。
	schemaMigrationTables = append(schemaMigrationTables, schemaMigrationP6PriceTables...)
}

// p6PriceSeedMarkKey settings 键：价格 v1 种子是否已生成（幂等标记）
const p6PriceSeedMarkKey = "p6_price_seed_v1"

// MigrateBillingV2PriceSeed 从旧 price_rules 生成价格版本 v1 种子（幂等）。
// 为什么只建 v1：现有 price_rules 仍被旧计费链路读取（阶段 6 并行新增，不切主链路）；v1 = 当前挂牌价的冻结拷贝，
// 管理员改 v2 不影响旧规则，回滚也不用动旧表；v1 以 active、effective_from=0 发布保证 Resolve 立刻可用。
// 幂等靠 settings 标记 p6_price_seed_v1 + 版本已存在时复用、(version, source, model) 已存在的规则行跳过；旧表不存在
// （安装早期）安全跳过、不写标记由下次启动重试；中途失败也只在下次启动续跑。详见 ADR 0006 §3。
func (a *App) MigrateBillingV2PriceSeed() {
	if a == nil || a.DB == nil {
		return
	}
	if a.SettingGet(p6PriceSeedMarkKey, "") == "1" {
		return
	}
	if !a.tableExists("price_rules") {
		return
	}
	// ① 版本 v1（platform scope、active、effective_from=0）；已存在则复用
	versionID := int64(a.SettingInt("p6_price_seed_version_id", 0))
	if versionID <= 0 {
		rows, err := a.DB.Query("SELECT id FROM price_versions WHERE scope = 'platform' AND version = 1 LIMIT 1")
		if err != nil {
			return
		}
		if len(rows) > 0 {
			versionID = int64Of(rows[0], "id")
		} else {
			if _, _, err := a.DB.Exec(
				"INSERT INTO price_versions (scope, version, status, effective_from, created_by, created_at) "+
					"VALUES ('platform', 1, 'active', 0, 'migrate', ?)",
				a.Now().Unix()); err != nil {
				return
			}
			rows, err = a.DB.Query("SELECT id FROM price_versions WHERE scope = 'platform' AND version = 1 LIMIT 1")
			if err != nil || len(rows) == 0 {
				return
			}
			versionID = int64Of(rows[0], "id")
		}
		_ = a.SettingPut("p6_price_seed_version_id", itoa64(versionID))
	}
	// ② 规则拷贝：一条启用中的旧 price_rules → 一条 price_rules_v2
	rows, err := a.DB.Query(
		"SELECT id, source_id, model, input_price, output_price, cached_price, " +
			"input_price_offpeak, output_price_offpeak, cached_price_offpeak, remark " +
			"FROM price_rules WHERE enabled = 1 ORDER BY id ASC")
	if err != nil {
		return
	}
	for _, row := range rows {
		model := strOf(row, "model")
		if model == "" {
			model = "*"
		}
		src := nullableSource(row)
		// 已存在同 (version, source, model) 的种子行则跳过
		if exists, err := a.DB.Query(
			"SELECT id FROM price_rules_v2 WHERE version_id = ? AND source_id <=> ? AND model = ? LIMIT 1",
			versionID, src, model); err == nil && len(exists) > 0 {
			continue
		}
		// 旧价 decimal 元/千token → µ 元/百万 token
		inU, okIn := priceDecToMicro(row, "input_price")
		outU, okOut := priceDecToMicro(row, "output_price")
		cacheU, okCache := priceDecToMicro(row, "cached_price")
		if !okIn || !okOut || !okCache {
			continue
		}
		offIn, _ := offpeakDecToMicro(row, "input_price_offpeak")
		offOut, _ := offpeakDecToMicro(row, "output_price_offpeak")
		offCache, _ := offpeakDecToMicro(row, "cached_price_offpeak")
		if _, _, err := a.DB.Exec(
			"INSERT INTO price_rules_v2 (version_id, source_id, model, alias_model, resource_pool, currency, "+
				"input_microusd, output_microusd, cache_read_microusd, cache_write_microusd, "+
				"peak_input_microusd, peak_output_microusd, peak_cache_read_microusd, "+
				"offpeak_input_microusd, offpeak_output_microusd, offpeak_cache_read_microusd, note, created_at) "+
				"VALUES (?, ?, ?, ?, '', 'CNY', ?, ?, ?, 0, ?, ?, ?, ?, ?, ?, ?, ?)",
			versionID, src, model, BillingModelCanonical(model),
			inU, outU, cacheU,
			inU, outU, cacheU, // 高峰基准价 = 当前挂牌价（旧表只有一组价，峰时段即挂牌价）
			offIn, offOut, offCache,
			strOf(row, "remark")+" [price_rules:"+itoa64(int64Of(row, "id"))+"]",
			a.Now().Unix(),
		); err != nil {
			return
		}
	}
	_ = a.SettingPut(p6PriceSeedMarkKey, "1")
}

// nullableSource 旧源 price_rules.source_id NULL=全局 → 新表也存 NULL（用 any 传参）
func nullableSource(row map[string]any) any {
	v, ok := row["source_id"]
	if !ok || v == nil {
		return nil
	}
	if s, ok := v.(string); ok && s == "" {
		return nil
	}
	return int64Of(row, "source_id")
}

// priceDecToMicro decimal 元/千token → µ 元/百万 token。
// 旧价 × 1000（每千 → 每百万）= 元/百万；再 × 1e6 = µ 元/百万。
// 用字符串解析避免 float 尾差（价格配置只有 6 位小数）。
func priceDecToMicro(row map[string]any, key string) (int64, bool) {
	v, ok := row[key]
	if !ok || v == nil {
		return 0, false
	}
	s := priceValStr(v)
	if s == "" {
		return 0, false
	}
	microYuan, err := parseDecMicro(s)
	if err != nil {
		return 0, false
	}
	// 元/千token → µ/百万token：×1000（每千到每百万的倍数）
	return microYuan * 1000, true
}

// offpeakDecToMicro 谷价：NULL（未配）返回 0；配置了则同价换算
func offpeakDecToMicro(row map[string]any, key string) (int64, bool) {
	v, ok := row[key]
	if !ok || v == nil {
		return 0, false
	}
	if s, ok := v.(string); ok && s == "" {
		return 0, false
	}
	m, ok := priceDecToMicro(row, key)
	if !ok {
		return 0, false
	}
	return m, true
}

// priceValStr 把行值（string/[]byte/数字）转成字符串（旧表 decimal 列多为字符串）
func priceValStr(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []byte:
		return string(x)
	case int64:
		return itoa64(x)
	case float64:
		// 旧表 decimal 在 mydb 文本协议里常以字符串返回；float 仅兜底
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return ""
}

// parseDecMicro 解析「元」十进制字符串 → µ 元（与 money.Micro 同口径的本地解析，
// 避免迁移包 import 循环；只处理正数价格，空/非法返回 error）。
func parseDecMicro(s string) (int64, error) {
	neg := false
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	s = s[i:]
	if s == "" {
		return 0, errBadPriceStr
	}
	if s[0] == '-' {
		neg = true
		s = s[1:]
	} else if s[0] == '+' {
		s = s[1:]
	}
	intPart, fracPart := s, ""
	for j := 0; j < len(s); j++ {
		if s[j] == '.' {
			intPart, fracPart = s[:j], s[j+1:]
			break
		}
	}
	var whole int64
	for j := 0; j < len(intPart); j++ {
		c := intPart[j]
		if c < '0' || c > '9' {
			return 0, errBadPriceStr
		}
		whole = whole*10 + int64(c-'0')
	}
	if len(fracPart) > 6 {
		fracPart = fracPart[:6]
	}
	var frac int64
	for j := 0; j < 6; j++ {
		var d int64
		if j < len(fracPart) {
			c := fracPart[j]
			if c < '0' || c > '9' {
				return 0, errBadPriceStr
			}
			d = int64(c - '0')
		}
		frac = frac*10 + d
	}
	res := whole*1_000_000 + frac
	if neg {
		res = -res
	}
	return res, nil
}

// errBadPriceStr 旧价格十进制解析失败
var errBadPriceStr = &priceParseError{}

type priceParseError struct{}

func (e *priceParseError) Error() string { return "migrate: 价格十进制字符串非法" }

// itoa64 int64 → 十进制字符串（迁移日志/备注用）
func itoa64(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	var buf [24]byte
	i := len(buf)
	u := uint64(v)
	if neg {
		u = uint64(-v)
	}
	for u > 0 {
		i--
		buf[i] = byte('0' + u%10)
		u /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
