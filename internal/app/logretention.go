// 日志自动过期清理（请求日志 / 余额流水 / 载荷文件 / 调试与结构化日志），
// 保留天数按类型配置（settings: log_retention_days，JSON）。
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// 日志保留期配置键（存 settings 表，管理员可在系统设置里改）
const (
	// SettingLogRetainDays 请求日志保留天数（旧整型键，兼容保留）
	SettingLogRetainDays = "log_retain_days"
	// SettingBalanceLogRetainDays 余额流水保留天数
	SettingBalanceLogRetainDays = "balance_log_retain_days"
	// SettingLogRetentionDays 按类型保留天数（JSON：request_logs/payload/debug_log/structured_log）
	SettingLogRetentionDays = "log_retention_days"
)

// 保留类型标识（同时是 dry-run 返回 map 的键）
const (
	RetentionRequestLogs   = "request_logs"
	RetentionPayload       = "payload"
	RetentionDebugLog      = "debug_log"
	RetentionStructuredLog = "structured_log"
)

// 默认保留天数（需求指定）
const (
	DefaultLogRetainDays        = 7
	DefaultBalanceLogRetainDays = 15
	DefaultPayloadRetainDays    = 15
	DefaultDebugLogRetainDays   = 15
	DefaultStructuredRetainDays = 7
)

// 保留期上下限
//
// 下限 1 天：0 或负数在语义上等于「不保留/全删」，那是危险操作，
// 不该由「填了个 0」意外触发——要清空请用手动清理按钮。
// 上限 3650 天（10 年）：防止填成极大值后「看似开启、实则永不清理」。
const (
	minRetainDays = 1
	maxRetainDays = 3650
)

// MinRetainDays 保留期下限（供管理端接口返回给前端渲染 min）
func MinRetainDays() int { return minRetainDays }

// MaxRetainDays 保留期上限
func MaxRetainDays() int { return maxRetainDays }

// protectedAuditTables 禁止自动清理的账务与审计表白名单（单一来源）
//
// 资金审计与安全审计要求只增不删，任何自动清理都不得触碰这些表。
var protectedAuditTables = []string{
	"balance_audit_logs",
	"admin_audit_logs",
	"risk_events",
	"balance_logs_v2",
	"ledger_entries",
}

// ProtectedAuditTables 返回禁止自动清理的账务与审计表清单（供测试断言）
func ProtectedAuditTables() []string {
	out := make([]string, len(protectedAuditTables))
	copy(out, protectedAuditTables)
	return out
}

// isProtectedTable 判断表名是否在禁止清理白名单中（清理前兜底校验）
func isProtectedTable(table string) bool {
	t := strings.ToLower(strings.TrimSpace(table))
	for _, p := range protectedAuditTables {
		if p == t {
			return true
		}
	}
	return false
}

// LogRetentionPolicy 按类型的日志保留天数
//
// 字段：RequestLogs 请求日志行、Payload 载荷文件、DebugLog 调试日志文件、
// StructuredLog 结构化日志文件。
type LogRetentionPolicy struct {
	RequestLogs   int
	Payload       int
	DebugLog      int
	StructuredLog int
}

// defaultLogRetentionPolicy 默认按类型保留天数（request_logs 沿用旧键口径）
func (a *App) defaultLogRetentionPolicy() LogRetentionPolicy {
	return LogRetentionPolicy{
		RequestLogs:   a.LogRetainDays(),
		Payload:       DefaultPayloadRetainDays,
		DebugLog:      DefaultDebugLogRetainDays,
		StructuredLog: DefaultStructuredRetainDays,
	}
}

// LogRetentionPolicy 解析按类型保留天数；JSON 解析失败回退默认，越界用 clampRetainDays
func (a *App) LogRetentionPolicy() LogRetentionPolicy {
	p := a.defaultLogRetentionPolicy()
	raw := a.SettingGet(SettingLogRetentionDays, "")
	if raw == "" {
		return p
	}
	var m map[string]int
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return p
	}
	if v, ok := m[RetentionRequestLogs]; ok {
		p.RequestLogs = a.clampRetainDays(v)
	}
	if v, ok := m[RetentionPayload]; ok {
		p.Payload = a.clampRetainDays(v)
	}
	if v, ok := m[RetentionDebugLog]; ok {
		p.DebugLog = a.clampRetainDays(v)
	}
	if v, ok := m[RetentionStructuredLog]; ok {
		p.StructuredLog = a.clampRetainDays(v)
	}
	return p
}

// LogRetainDays 当前生效的请求日志保留天数
func (a *App) LogRetainDays() int {
	return a.SettingIntBounded(SettingLogRetainDays)
}

// BalanceLogRetainDays 当前生效的余额流水保留天数
func (a *App) BalanceLogRetainDays() int {
	return a.clampRetainDays(a.SettingInt(SettingBalanceLogRetainDays, DefaultBalanceLogRetainDays))
}

// clampRetainDays 夹到合法区间；越界一律回落到默认值而不是静默取极值，
// 避免「配置写错」被当成「管理员真的想设 1 天」。
func (a *App) clampRetainDays(n int) int {
	if n < minRetainDays || n > maxRetainDays {
		return DefaultLogRetainDays
	}
	return n
}

// structuredLogDir 结构化日志目录（<RuntimeDir>/logs）
func (a *App) structuredLogDir() string {
	if a.Cfg == nil || a.Cfg.RuntimeDir == "" {
		return ""
	}
	return filepath.Join(a.Cfg.RuntimeDir, "logs")
}

// structuredLogFilesBefore 列出日期早于 cutoffDay 的结构化日志文件（app-YYYY-MM-DD.log）
func (a *App) structuredLogFilesBefore(cutoffDay string) []string {
	dir := a.structuredLogDir()
	if dir == "" {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasPrefix(name, "app-") || !strings.HasSuffix(name, ".log") {
			continue
		}
		day := strings.TrimSuffix(strings.TrimPrefix(name, "app-"), ".log")
		if _, err := time.Parse("2006-01-02", day); err != nil {
			continue
		}
		if day >= cutoffDay {
			continue
		}
		out = append(out, filepath.Join(dir, name))
	}
	sort.Strings(out)
	return out
}

// debugLogFilesBefore 列出修改日期早于 cutoffDay 的 debug.log 及轮转文件
func (a *App) debugLogFilesBefore(cutoffDay string) []string {
	if a.Cfg == nil || a.Cfg.RuntimeDir == "" {
		return nil
	}
	entries, err := os.ReadDir(a.Cfg.RuntimeDir)
	if err != nil {
		return nil
	}
	loc := a.locOrUTC()
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasPrefix(name, "debug") || !strings.Contains(name, ".log") {
			continue
		}
		if name == "debug.log" {
			continue // 当前正在写入的调试日志不自动清理/归档
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		day := info.ModTime().In(loc).Format("2006-01-02")
		if day >= cutoffDay {
			continue
		}
		out = append(out, filepath.Join(a.Cfg.RuntimeDir, name))
	}
	sort.Strings(out)
	return out
}

// payloadDirsBefore 列出早于 cutoffDay 的载荷日期目录名（YYYY-MM-DD）
func (a *App) payloadDirsBefore(cutoffDay string) []string {
	entries, err := os.ReadDir(a.PayloadRoot())
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if !payloadRelRe.MatchString(name + "/x") {
			continue
		}
		if _, err := time.Parse("2006-01-02", name); err != nil {
			continue
		}
		if name >= cutoffDay {
			continue
		}
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// payloadFilesBefore 列出早于 cutoffDay 的载荷文件绝对路径
func (a *App) payloadFilesBefore(cutoffDay string) []string {
	var out []string
	for _, day := range a.payloadDirsBefore(cutoffDay) {
		dir := filepath.Join(a.PayloadRoot(), day)
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	return out
}

// PurgeExpiredRequestLogs 删除超过 request_logs 保留天数的请求日志，返回删除行数。
// 分批删除（每批 3000 行、批间 200ms，走 idx_created）；载荷文件另行处理。
func (a *App) PurgeExpiredRequestLogs() int {
	if a.DB == nil || isProtectedTable(RetentionRequestLogs) {
		return 0
	}
	days := a.LogRetentionPolicy().RequestLogs
	cutoff := a.Now().AddDate(0, 0, -days).Format("2006-01-02 15:04:05")
	const batchSize = 3000
	var affected int64
	for {
		n, _, err := a.DB.Exec(
			"DELETE FROM request_logs WHERE created_at < ? ORDER BY id LIMIT ?", cutoff, batchSize)
		if err != nil {
			log.Printf("请求日志自动过期失败（保留 %d 天）：%v", days, err)
			break
		}
		affected += n
		if n < int64(batchSize) {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if affected <= 0 {
		return 0
	}
	log.Printf("请求日志自动过期：删除 %d 条（保留 %d 天）", affected, days)
	return int(affected)
}

// PurgeExpiredPayloadFiles 删除超过 payload 保留天数的载荷文件，返回删除文件数
func (a *App) PurgeExpiredPayloadFiles() int {
	days := a.LogRetentionPolicy().Payload
	cutoffDay := a.Now().AddDate(0, 0, -days).Format("2006-01-02")
	n := a.PayloadPurgeBefore(cutoffDay)
	if n > 0 {
		log.Printf("载荷文件自动过期：删除 %d 个（保留 %d 天）", n, days)
	}
	return n
}

// PurgeExpiredDebugLogs 删除超过 debug_log 保留天数的调试日志文件，返回删除文件数
func (a *App) PurgeExpiredDebugLogs() int {
	days := a.LogRetentionPolicy().DebugLog
	cutoffDay := a.Now().AddDate(0, 0, -days).Format("2006-01-02")
	n := 0
	for _, p := range a.debugLogFilesBefore(cutoffDay) {
		if os.Remove(p) == nil {
			n++
		}
	}
	if n > 0 {
		log.Printf("调试日志自动过期：删除 %d 个文件（保留 %d 天）", n, days)
	}
	return n
}

// PurgeExpiredStructuredLogs 删除超过 structured_log 保留天数的结构化日志文件，返回删除文件数
func (a *App) PurgeExpiredStructuredLogs() int {
	days := a.LogRetentionPolicy().StructuredLog
	cutoffDay := a.Now().AddDate(0, 0, -days).Format("2006-01-02")
	n := 0
	for _, p := range a.structuredLogFilesBefore(cutoffDay) {
		if os.Remove(p) == nil {
			n++
		}
	}
	if n > 0 {
		log.Printf("结构化日志自动过期：删除 %d 个文件（保留 %d 天）", n, days)
	}
	return n
}

// PurgeExpiredLogsDryRun 按类型统计「若执行清理将删除多少」，不实际删除
//
// 返回键：request_logs（行数）/ payload（文件数）/ debug_log（文件数）/ structured_log（文件数）。
func (a *App) PurgeExpiredLogsDryRun() map[string]int64 {
	pol := a.LogRetentionPolicy()
	now := a.Now()
	res := map[string]int64{
		RetentionRequestLogs:   0,
		RetentionPayload:       0,
		RetentionDebugLog:      0,
		RetentionStructuredLog: 0,
	}
	if a.DB != nil && !isProtectedTable(RetentionRequestLogs) {
		cutoff := now.AddDate(0, 0, -pol.RequestLogs).Format("2006-01-02 15:04:05")
		if row, err := a.DB.QueryRow(
			"SELECT COUNT(*) AS n FROM request_logs WHERE created_at < ?", cutoff); err == nil {
			res[RetentionRequestLogs] = anyToInt64(row["n"])
		}
	}
	payCutoff := now.AddDate(0, 0, -pol.Payload).Format("2006-01-02")
	res[RetentionPayload] = int64(len(a.payloadFilesBefore(payCutoff)))
	dbgCutoff := now.AddDate(0, 0, -pol.DebugLog).Format("2006-01-02")
	res[RetentionDebugLog] = int64(len(a.debugLogFilesBefore(dbgCutoff)))
	strCutoff := now.AddDate(0, 0, -pol.StructuredLog).Format("2006-01-02")
	res[RetentionStructuredLog] = int64(len(a.structuredLogFilesBefore(strCutoff)))
	return res
}

// anyToInt64 把 mydb 查询结果里的数值列安全转成 int64
func anyToInt64(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case int:
		return int64(x)
	case uint64:
		return int64(x)
	case float64:
		return int64(x)
	case []byte:
		return parseDecimalInt(string(x))
	case string:
		return parseDecimalInt(x)
	}
	return 0
}

// parseDecimalInt 解析十进制整数字符串（非数字返回 0）
func parseDecimalInt(s string) int64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	var n int64
	neg := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if i == 0 && c == '-' {
			neg = true
			continue
		}
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int64(c-'0')
	}
	if neg {
		n = -n
	}
	return n
}

// PurgeExpiredBalanceLogs 删除超过保留期的余额流水，返回删除行数
//
// 注意：这只删 balance_logs（流水明细），**不动** users.balance /
// granted_balance 与 usage_daily —— 删明细不应影响账户余额与报表；
// 账务审计表（ProtectedAuditTables）一律不碰。
func (a *App) PurgeExpiredBalanceLogs() int {
	if a.DB == nil {
		return 0
	}
	days := a.BalanceLogRetainDays()
	cutoff := a.Now().AddDate(0, 0, -days).Format("2006-01-02 15:04:05")
	affected, _, err := a.DB.Exec("DELETE FROM balance_logs WHERE created_at < ?", cutoff)
	if err != nil {
		log.Printf("余额流水自动过期失败（保留 %d 天）：%v", days, err)
		return 0
	}
	if affected > 0 {
		log.Printf("余额流水自动过期：删除 %d 条（保留 %d 天）", affected, days)
	}
	return int(affected)
}

// logPurgeMarkKey 每日清理的幂等标记键
const logPurgeMarkKey = "purge:logs"

// logPurgeTypedMarkKey 按类型清理的幂等标记键
const logPurgeTypedMarkKey = "purge:logs:typed"

// moderationPurgeMarkKey 违规留证每日清理的幂等标记键
const moderationPurgeMarkKey = "purge:moderation"

// maybePurgeModeration 每日一次清理过期违规留证
//
// 与 maybePurgeExpiredLogs 同一套幂等思路：Redis 日期标记控制频率，
// 标记写在**成功之后**——删除失败时当天还要能重试。
func (s *workerTasks) maybePurgeModeration() {
	today := s.app.Now().Format("2006-01-02")
	if v, err := s.app.Redis.Get(moderationPurgeMarkKey); err == nil && v == today {
		return // 今天已清理过
	}
	n := s.app.PurgeExpiredModeration()
	s.app.Redis.SetEX(moderationPurgeMarkKey, 25*3600, today)
	if n > 0 {
		log.Printf("违规留证过期清理完成：删除 %d 个文件", n)
	}
}

// maybePurgeExpiredLogs 每日一次清理过期日志（兼容入口：含余额流水与探测记录）
// 详细决策记录已移入知识库与提交说明。
func (s *workerTasks) maybePurgeExpiredLogs() {
	today := s.app.Now().Format("2006-01-02")
	if s.app.Redis != nil {
		if v, err := s.app.Redis.Get(logPurgeMarkKey); err == nil && v == today {
			return // 今天已清理过
		}
	}
	reqN := s.app.PurgeExpiredRequestLogs()
	payN := s.app.PurgeExpiredPayloadFiles()
	dbgN := s.app.PurgeExpiredDebugLogs()
	strN := s.app.PurgeExpiredStructuredLogs()
	balN := s.app.PurgeExpiredBalanceLogs()
	probeN := s.app.PurgeExpiredProbeLogs()
	if s.app.Redis != nil {
		s.app.Redis.SetEX(logPurgeMarkKey, 25*3600, today)
	}
	if reqN+payN+dbgN+strN+balN+probeN > 0 {
		log.Printf("日志过期清理完成：请求日志 %d 条 / 载荷 %d 个 / 调试日志 %d 个 / 结构化日志 %d 个 / 余额流水 %d 条 / 探测记录 %d 条",
			reqN, payN, dbgN, strN, balN, probeN)
	}
}

// maybePurgeExpiredLogsByType 每日一次按类型清理过期日志（供巡检池 log_retention 任务挂载）
func (s *workerTasks) maybePurgeExpiredLogsByType() {
	today := s.app.Now().Format("2006-01-02")
	if s.app.Redis != nil {
		if v, err := s.app.Redis.Get(logPurgeTypedMarkKey); err == nil && v == today {
			return
		}
	}
	reqN := s.app.PurgeExpiredRequestLogs()
	payN := s.app.PurgeExpiredPayloadFiles()
	dbgN := s.app.PurgeExpiredDebugLogs()
	strN := s.app.PurgeExpiredStructuredLogs()
	if s.app.Redis != nil {
		s.app.Redis.SetEX(logPurgeTypedMarkKey, 25*3600, today)
	}
	if reqN+payN+dbgN+strN > 0 {
		log.Printf("按类型日志清理完成：请求日志 %d 条 / 载荷 %d 个 / 调试日志 %d 个 / 结构化日志 %d 个",
			reqN, payN, dbgN, strN)
	}
}
