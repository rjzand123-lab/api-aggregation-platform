// 阶段 7 T7.12：管理操作审计（admin_audit_logs）。
//
// 与现有资金审计的分工：balance_audit_logs（auditlog.go）记的是钱（入账、
// 扣减、互转）；本表记的是管理动作（谁、什么时候、在哪个管理路由上、
// 对哪个对象、干成了没有、从哪个 IP、带什么 request_id）。排查「后台被

// 人动了什么」按这张表查；排查「这笔钱怎么没了」仍看资金账本。
//
// 只增不删：表没有 updated_at、没有状态列，写入后不存在「改」的入口；
// 本文件也不提供 Delete 函数（只有写入与查询）。清理必须是管理员在后台
// 显式执行的独立接口 + 审计，不在写入路径上。

//
// 敏感字段脱敏：管理路由的请求体里可能有密码、密钥、token、验证码。
// detail 里**绝不**落整段请求体：只落 AuditDetailFields 白名单字段，
// 并按 AuditSensitiveFields 遮蔽（留前 4 后 2，或整体 ***）。
// 这条比「写进去再说」保守，是因为审计表本身可被 readonly 角色查看——

// 不能让它变成第二个密钥泄露面。

package app

import (
	"encoding/json"
	"errors"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// AdminAuditEntry 一条管理操作审计（写入 admin_audit_logs）
type AdminAuditEntry struct {
	AdminID       int
	AdminUsername string
	Route         string
	Method        string
	TargetType    string
	TargetID      string
	Result        int // 1=成功 0=失败
	ErrorMessage  string
	ClientIP      string
	UserAgent     string
	RequestID     string
	Detail        string // 脱敏后的变更摘要
	CreatedAt     time.Time
}

// AdminAuditDetailFields 允许写进 detail 的字段白名单（键名小写下划线）
//
// 只收「能说明这次操作干了什么」的标识与开关类字段：id、状态、额度、
// 数量。密码/密钥/token/验证码/请求体原文一律不进 detail——
// 请求体里什么都可能有，整段落库等于把密钥抄了一份到审计表。
var AdminAuditDetailFields = []string{
	"id", "uid", "user_id", "key_id", "source_id", "model_id", "order_id",
	"route", "type", "status", "action", "enabled", "level", "tier",
	"amount", "quota", "limit", "rpm_limit", "tpm_limit", "max_concurrent",
	"daily_limit", "reason", "remark", "name",
}

// AuditSensitiveFields 敏感字段名（命中即遮蔽；小写比较）
//
// 之所以既做白名单又做黑名单：白名单挡「没想过的字段」，黑名单挡
// 「白名单里某个字段名本身是敏感词」（如 name 不会被遮蔽，但名为
// password 的字段绝不该进白名单——它压根进不了，这里再兜一层）。
var AuditSensitiveFields = []string{
	"password", "pass", "passwd", "pass_hash", "secret", "token",
	"api_key", "apikey", "key", "authorization", "cookie", "csrf",
	"private_key", "credential", "code", "verify_code", "captcha",
}

// adminAuditQueueCap 管理审计写入队列长度（管理操作频率低，1 条/秒都算多）
const adminAuditQueueCap = 256

// adminAuditFlushEvery 兜底刷盘间隔
const adminAuditFlushEvery = time.Second

// adminAuditBatch 单批落库行数上限
const adminAuditBatch = 32

// adminAuditQueue 管理审计的有界队列（写失败只记日志，不能反过来让管理
// 接口报错——「审计没写进去」不该表现为「操作失败」）
type adminAuditQueue struct {
	ch       chan AdminAuditEntry
	app      atomic.Pointer[App]
	started  atomic.Bool
	stop     chan struct{}
	stopOnce sync.Once
	done     chan struct{}
	dropped  atomic.Int64
	// lastDropLog 上次因队列满打日志的时间（节流：一分钟最多一条）
	lastDropLog atomic.Int64
}

var auditQ = &adminAuditQueue{done: make(chan struct{}), stop: make(chan struct{}), ch: make(chan AdminAuditEntry, adminAuditQueueCap)}

// WriteAdminAudit 投递一条管理操作审计（非阻塞；队列满丢弃并记日志）
func (a *App) WriteAdminAudit(e AdminAuditEntry) {
	if a == nil {
		return
	}
	e = a.cleanAdminAudit(e)
	auditQ.app.Store(a)
	auditQ.start()
	select {
	case auditQ.ch <- e:
	default:
		if a.spoolAudit([]AdminAuditEntry{e}) == nil {
			return
		}
		n := auditQ.dropped.Add(1)
		now := time.Now().Unix()
		prev := auditQ.lastDropLog.Load()
		if adminAuditLess(prev, now) && auditQ.lastDropLog.CompareAndSwap(prev, now) {
			log.Printf("[audit] 补偿队列已满，丢弃 %d 条", n)
		}
	}
}

func (a *App) cleanAdminAudit(e AdminAuditEntry) AdminAuditEntry {
	if e.CreatedAt.IsZero() {
		e.CreatedAt = a.Now()
	}
	e.Detail = auditDetailClean(e.Detail)
	e.ErrorMessage = SanitizeLogText(e.ErrorMessage, 255)
	e.UserAgent = SanitizeLogText(e.UserAgent, 255)
	e.ClientIP = truncateRunes(e.ClientIP, 45)
	e.RequestID = truncateRunes(e.RequestID, 64)
	e.TargetID = truncateRunes(e.TargetID, 64)
	e.TargetType = truncateRunes(e.TargetType, 32)
	e.Route = truncateRunes(e.Route, 64)
	e.Method = truncateRunes(e.Method, 8)
	e.AdminUsername = truncateRunes(e.AdminUsername, 50)
	if e.Route == "" {
		e.Route = "unknown"
	}
	if e.Method == "" {
		e.Method = "POST"
	}
	return e
}

func (a *App) WriteAdminAuditSync(e AdminAuditEntry) error {
	if a == nil || a.DB == nil {
		return errors.New("audit unavailable")
	}
	return a.insertAdminAudit([]AdminAuditEntry{a.cleanAdminAudit(e)})
}

// adminAuditLess 判断是否比上次慢到「可以打一条日志」（节流）
func adminAuditLess(last int64, now int64) bool { return now-last >= 60 }

// start 惰性启动后台消费者
func (q *adminAuditQueue) start() {
	if q.started.CompareAndSwap(false, true) {

		go q.loop()
	}
}

// loop 攒批刷库
func (q *adminAuditQueue) loop() {
	defer close(q.done)
	batch := make([]AdminAuditEntry, 0, adminAuditBatch)
	ticker := time.NewTicker(adminAuditFlushEvery)
	defer ticker.Stop()
	flush := func() {
		if len(batch) == 0 {
			return
		}
		if err := q.app.Load().insertAdminAudit(batch); err != nil {
			if e := q.app.Load().spoolAudit(batch); e != nil {
				log.Printf("[audit] 补偿失败，条数 %d: %v", len(batch), e)
			}
		}
		batch = batch[:0]
	}
	for {
		select {
		case e := <-q.ch:
			batch = append(batch, e)
			if len(batch) >= adminAuditBatch {
				flush()
			}
		case <-ticker.C:
			flush()
			q.app.Load().replayAudit()
		case <-q.stop:
			for len(q.ch) > 0 {
				batch = append(batch, <-q.ch)
			}
			flush()
			return
		}
	}
}

// StopAdminAuditQueue 停止审计队列并刷完剩余（进程退出/测试清理；幂等）
func StopAdminAuditQueue() {
	auditQ.stopOnce.Do(func() {
		if auditQ.started.Load() {
			close(auditQ.stop)
			<-auditQ.done
		}
	})
}

// insertAdminAudit 批量写入 admin_audit_logs（多值 INSERT，单次往返）
func (a *App) insertAdminAudit(batch []AdminAuditEntry) error {
	if a.DB == nil || len(batch) == 0 {
		return nil
	}
	var b strings.Builder
	b.WriteString("INSERT INTO admin_audit_logs (admin_id, admin_username, route, method, target_type, " +
		"target_id, result, error_message, client_ip, user_agent, request_id, detail, created_at) VALUES ")
	args := make([]any, 0, len(batch)*13)
	for i, e := range batch {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString("(?,?,?,?,?,?,?,?,?,?,?,?,?)")
		args = append(args, e.AdminID, e.AdminUsername, e.Route, e.Method, e.TargetType,
			e.TargetID, e.Result, e.ErrorMessage, e.ClientIP, e.UserAgent, e.RequestID,
			e.Detail, e.CreatedAt.Format(time.DateTime))
	}
	_, _, err := a.DB.Exec(b.String(), args...)
	return err
}

// auditDetailClean 清洗 detail：只保留白名单字段 + 敏感字段遮蔽 + 长度上限
//
// 输入可能是 JSON 对象文本或普通摘要文本。JSON 就按字段过滤；不是 JSON
// 就原样保留（但仍截断 + 遮蔽像密钥的长串），避免把调用方的自由文本吞掉。
func auditDetailClean(detail string) string {
	detail = strings.TrimSpace(detail)
	if detail == "" {
		return ""
	}
	// 敏感长串统一遮蔽（Key/Token 形态：>=16 位字母数字混排）
	detail = maskLongSecrets(detail)
	if len(detail) > 2000 {
		detail = detail[:2000]
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(detail), &m); err != nil {
		return detail // 普通文本：上面已做遮蔽与截断
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		lk := strings.ToLower(k)
		if auditFieldSensitive(lk) {
			out[k] = "***"
			continue
		}
		if !auditFieldAllowed(lk) {
			continue // 白名单外：整字段丢弃（不落请求体原文）
		}
		out[k] = v
	}
	b, err := json.Marshal(out)
	if err != nil {
		return detail
	}
	return string(b)
}

// auditFieldSensitive 字段名是否敏感
func auditFieldSensitive(k string) bool {
	for _, s := range AuditSensitiveFields {
		if k == s || strings.Contains(k, s) {
			return true
		}
	}
	return false
}

// auditFieldAllowed 字段是否在白名单内
func auditFieldAllowed(k string) bool {
	for _, f := range AdminAuditDetailFields {
		if k == f {
			return true
		}
	}
	return false
}

// maskLongSecrets 把疑似密钥的长串替换为 ***
//
// 判定：连续 >=16 位且同时含字母与数字的 token（Key/Token/Base64 的
// 典型形态）。纯数字（金额、时间戳）与纯字母（状态词）不动。
func maskLongSecrets(s string) string {
	var b strings.Builder
	start := -1
	hasAlpha, hasDigit := false, false
	isAlnum := func(c byte) bool {
		return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
	}
	flush := func(end int) {
		if start >= 0 {
			tok := s[start:end]
			if len(tok) >= 16 && hasAlpha && hasDigit {
				b.WriteString("***")
			} else {
				b.WriteString(tok)
			}
		}
		start = -1
		hasAlpha, hasDigit = false, false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if isAlnum(c) {
			if start < 0 {
				start = i
			}
			if c >= '0' && c <= '9' {
				hasDigit = true
			} else {
				hasAlpha = true
			}
			continue
		}
		flush(i)
		b.WriteByte(c)
	}
	flush(len(s))
	return b.String()
}

// AuditMaskSecrets 对一段自由文本做密钥形态遮蔽（供 httpsrv 审计错误文案用）
//
// 只是 maskLongSecrets 的导出别名：错误文案里可能混进 Key/Token 形态的
// 长串，落 admin_audit_logs.error_message 之前要先过这一层。
func AuditMaskSecrets(s string) string { return maskLongSecrets(s) }

// truncateRunes 截断到 n 个字符（按 rune，避免把多字节字符切成乱码）
func truncateRunes(s string, n int) string {
	if n <= 0 || len(s) <= n {
		return s
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// AdminAuditFilter 管理操作审计查询条件（管理端 audit_ops 路由用）
type AdminAuditFilter struct {
	AdminID   int
	Route     string
	Result    *int // nil=不过滤；1=成功 0=失败
	Method    string
	ClientIP  string
	RequestID string
	Since     string // 起始时间（YYYY-MM-DD HH:MM:SS，可空）
	Until     string // 结束时间（可空）
	Page      int
	PageSize  int
}

// AdminAuditRow 查询结果行（管理端展示用；字段全部可空安全）
type AdminAuditRow struct {
	ID           int64
	AdminID      int
	Username     string
	Route        string
	Method       string
	TargetType   string
	TargetID     string
	Result       int
	ErrorMessage string
	ClientIP     string
	UserAgent    string
	RequestID    string
	Detail       string
	CreatedAt    string
}

// AdminAuditList 分页查询管理操作审计（只读；调用方负责权限校验）
//
// 返回 (行, 总数, 错误)。SQL 用参数化动态拼接，白名单字段才允许筛选，
// 排序固定 id DESC（时间倒序）——不接受调用方传排序表达式。
func (a *App) AdminAuditList(f AdminAuditFilter) ([]AdminAuditRow, int, error) {
	if a.DB == nil {
		return nil, 0, errRiskNoDB
	}
	if f.Page <= 0 {
		f.Page = 1
	}
	if f.PageSize <= 0 || f.PageSize > 200 {
		f.PageSize = 50
	}
	where := "1=1"
	args := []any{}
	if f.AdminID > 0 {
		where += " AND admin_id = ?"
		args = append(args, f.AdminID)
	}
	if f.Route != "" {
		where += " AND route = ?"
		args = append(args, f.Route)
	}
	if f.Result != nil {
		where += " AND result = ?"
		args = append(args, *f.Result)
	}
	if f.Method != "" {
		where += " AND method = ?"
		args = append(args, f.Method)
	}
	if f.ClientIP != "" {
		where += " AND client_ip = ?"
		args = append(args, f.ClientIP)
	}
	if f.RequestID != "" {
		where += " AND request_id = ?"
		args = append(args, f.RequestID)
	}
	if f.Since != "" {
		where += " AND created_at >= ?"
		args = append(args, f.Since)
	}
	if f.Until != "" {
		where += " AND created_at <= ?"
		args = append(args, f.Until)
	}
	row, err := a.DB.QueryRow("SELECT COUNT(*) AS n FROM admin_audit_logs WHERE "+where, args...)
	if err != nil {
		return nil, 0, err
	}
	total := intOf(row, "n")
	offset := (f.Page - 1) * f.PageSize
	queryArgs := append(append([]any{}, args...), f.PageSize, offset)
	rows, err := a.DB.Query(
		"SELECT id, admin_id, admin_username, route, method, target_type, target_id, result, "+
			"error_message, client_ip, user_agent, request_id, detail, created_at "+
			"FROM admin_audit_logs WHERE "+where+" ORDER BY id DESC LIMIT ? OFFSET ?", queryArgs...)
	if err != nil {
		return nil, 0, err
	}
	out := make([]AdminAuditRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, AdminAuditRow{
			ID:           int64(intOf(r, "id")),
			AdminID:      intOf(r, "admin_id"),
			Username:     strOf(r, "admin_username"),
			Route:        strOf(r, "route"),
			Method:       strOf(r, "method"),
			TargetType:   strOf(r, "target_type"),
			TargetID:     strOf(r, "target_id"),
			Result:       intOf(r, "result"),
			ErrorMessage: strOf(r, "error_message"),
			ClientIP:     strOf(r, "client_ip"),
			UserAgent:    strOf(r, "user_agent"),
			RequestID:    strOf(r, "request_id"),
			Detail:       strOf(r, "detail"),
			CreatedAt:    strOf(r, "created_at"),
		})
	}
	return out, total, nil
}

// AuditCleanDetailForTest 导出 auditDetailClean 给 httpsrv 测试断言用
func AuditCleanDetailForTest(detail string) string { return auditDetailClean(detail) }

// AdminAuditRouteSet 管理路由 → 审计目标类型（route 前缀归类；空=unknown）
//
// 供 httpsrv 侧在写路由执行后填 TargetType；这只是展示用的归类，
// 不改任何权限判定。
func AdminAuditTargetType(route string) string {
	switch {
	case strings.HasPrefix(route, "user"):
		return "user"
	case strings.HasPrefix(route, "key"), strings.HasPrefix(route, "k"):
		return "client_key"
	case strings.HasPrefix(route, "source"), strings.HasPrefix(route, "provider"),
		strings.HasPrefix(route, "model"), strings.HasPrefix(route, "upstream"),
		strings.HasPrefix(route, "abilities"):
		return "source"
	case strings.HasPrefix(route, "setting"), strings.HasPrefix(route, "rpm_"),
		strings.HasPrefix(route, "pay_"), strings.HasPrefix(route, "plan_"):
		return "settings"
	case strings.HasPrefix(route, "role"), strings.HasPrefix(route, "admin"):
		return "admin"
	case strings.HasPrefix(route, "product"), strings.HasPrefix(route, "price"):
		return "product"
	case strings.HasPrefix(route, "ticket"):
		return "ticket"
	case strings.HasPrefix(route, "order"), strings.HasPrefix(route, "refund"),
		strings.HasPrefix(route, "redeem"), strings.HasPrefix(route, "balance"):
		return "finance"
	case strings.HasPrefix(route, "risk"):
		return "risk_event"
	}
	return "unknown"
}

// 确保保留 time 与 sync/atomic 引用（结构字段使用）
var _ = time.Now
