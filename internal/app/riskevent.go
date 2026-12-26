// 阶段 7 T7.11：风控事件（risk_events）的写入队列与批量落库。
//
// 为什么异步 + 批量：写入点都在请求路径上（IP 违规、nonce 重放、Key 泄露
// 规则命中、异常消费、登录爆破，见 §4.3）。同步 INSERT 会把「已经要拒绝
// 的请求」再拖一次数据库往返；风控规则一旦命中脚本刷的 Key，事件量会

// 突然放大，同步写会把数据库一起拖垮。所以用内存有界队列 + 单个后台
// goroutine 批量 INSERT；队列满**丢弃**并节流记一条日志，绝不阻塞业务。
//
// 默认只告警，不自动处置：§4.3 明确自动动作默认仅 alert；disable_key
// 需要 settings 开关显式开启（默认关），且自动禁用时要写 admin_audit_logs。

// 本文件只负责「记事件 + 按开关决定是否禁用」，策略判定交给 internal/risk
// 的规则。禁用 Key 不退款、不改历史流水（禁止事项 3、4）。

package app

import (
	"encoding/json"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// 风险事件类型（risk_events.event_type，见 §3.3）
const (
	RiskEventKeyLeak       = "key_leak"       // Key 出现在异常来源（多 IP/多 UA 并发）
	RiskEventAbnormalSpend = "abnormal_spend" // 异常消费（速率/基线突变/异常单价）
	RiskEventIPViolation   = "ip_violation"   // IP 白/黑名单违规
	RiskEventReplay        = "replay"         // 签名 nonce 重放
	RiskEventBruteForce    = "brute_force"    // 登录爆破
)

// 风险事件处置动作（risk_events.action_taken）
const (
	RiskActionNone       = "none"        // 仅记录，未做任何动作
	RiskActionAlert      = "alert"       // 仅告警（默认）
	RiskActionDisableKey = "disable_key" // 自动禁用该 Key（需 settings 开关）
	RiskActionBlockIP    = "block_ip"    // 封禁 IP
)

// 风险事件严重度（risk_events.severity）
const (
	RiskSeverityInfo = 1 // info
	RiskSeverityWarn = 2 // warn
	RiskSeverityHigh = 3 // high
)

// SettingRiskAutoDisableKey 自动禁用 Key 的总开关（settings 键，默认关）
//
// 取值 "1" 才开启。默认关是 §4.3 的硬要求：风控误报自动禁用 Key 会让
// 用户直接断服，而事件本身默认只是 alert（管理员复核后再处置）。
const SettingRiskAutoDisableKey = "risk_auto_disable_key"

// RiskEvent 一条风险事件（写入 risk_events）
type RiskEvent struct {
	EventType    string
	Severity     int
	UserID       int
	ClientKeyID  int
	SourceID     int
	RequestLogID int64
	ClientIP     string
	Detail       string // 脱敏后的上下文 JSON
	ActionTaken  string
	CreatedAt    time.Time
}

// riskQueueCap 内存队列长度（有界；满了直接丢弃，绝不阻塞请求路径）
const riskQueueCap = 1024

// riskBatchSize 单次批量落库的行数上限
const riskBatchSize = 64

// riskFlushEvery 队列短暂空闲时的最长等待（秒）：事件不多时也保证 1s 内入库
const riskFlushEvery = time.Second

// riskQueue 有界事件队列 + 单消费者批量落库
type riskQueue struct {
	ch      chan RiskEvent
	app     *App
	started atomic.Bool
	// dropped 队列满被丢弃的事件数（节流日志用；只增不读业务值）
	dropped atomic.Int64
	// lastDropLog 上次因队列满打日志的时间（节流到 1 分钟一条）
	lastDropLog atomic.Int64
	stop        chan struct{}
	stopOnce    sync.Once
}

// riskQ 进程内单例队列（首次 Submit 时惰性启动后台 goroutine）
var riskQ = &riskQueue{ch: make(chan RiskEvent, riskQueueCap)}

// RiskEnabled 风控事件写入总开关（settings risk_events_enabled，默认开）
//
// 为什么要开关：风控表与规则是新增能力，线上如遇「事件刷屏把库打满」
// 可先关写入止血，不必回滚代码（§8 回滚原则：每项独立开关）。
func (a *App) RiskEnabled() bool {
	if a == nil {
		return false
	}
	return strings.TrimSpace(a.SettingGet("risk_events_enabled", "1")) != "0"
}

// RiskAutoDisableKey 是否允许风控自动禁用 Key（默认关，需显式开启）
func (a *App) RiskAutoDisableKey() bool {
	if a == nil {
		return false
	}
	return strings.TrimSpace(a.SettingGet(SettingRiskAutoDisableKey, "0")) == "1"
}

// SubmitRiskEvent 投递一条风险事件（非阻塞；队列满丢弃并节流告警）
//
// 这是所有风控写入点的**唯一入口**。调用方只填业务字段，不要自己拼
// action_taken——处置动作由 ApplyRiskActions 按开关决定（见下）。
func (a *App) SubmitRiskEvent(ev RiskEvent) {
	if a == nil || !a.RiskEnabled() {
		return
	}
	if ev.EventType == "" {
		ev.EventType = RiskEventIPViolation
	}
	if ev.Severity <= 0 {
		ev.Severity = RiskSeverityInfo
	}
	if ev.ActionTaken == "" {
		ev.ActionTaken = RiskActionAlert // 默认仅告警（§4.3）
	}
	if ev.CreatedAt.IsZero() {
		ev.CreatedAt = a.Now()
	}
	if len(ev.ClientIP) > 45 {
		ev.ClientIP = ev.ClientIP[:45]
	}
	if len(ev.Detail) > 2000 {
		ev.Detail = ev.Detail[:2000]
	}
	riskQ.app = a
	riskQ.start()
	select {
	case riskQ.ch <- ev:
	default:
		// 队列满：丢弃并节流记日志（每分钟最多一条），绝不让风控拖住请求
		n := riskQ.dropped.Add(1)
		now := time.Now().Unix()
		if prev := riskQ.lastDropLog.Load(); now-prev >= 60 && riskQ.lastDropLog.CompareAndSwap(prev, now) {
			log.Printf("[risk] 风险事件队列已满，已丢弃 %d 条（风控不影响业务请求）", n)
		}
	}
}

// ApplyRiskActions 按事件类型与 settings 开关决定处置动作，返回实际动作。
//
// 默认只返回 alert，不碰任何数据；只有以下两种情况会「动手」：
//   - risk_auto_disable_key=1 且事件类型是 key_leak / abnormal_spend
//     → 禁用该 Key，并写一条 admin_audit_logs（管理员可查到「系统禁的」）。

//
// 禁用 Key 不退款、不改流水：只 UPDATE enabled=0，历史消费记录原样保留。

func (a *App) ApplyRiskActions(ev RiskEvent) string {
	// 先记事件：即使自动处置失败，事件本身必须留痕（谁在什么时候触发了规则）
	action := RiskActionAlert
	autoDisable := a.RiskAutoDisableKey() &&
		(ev.EventType == RiskEventKeyLeak || ev.EventType == RiskEventAbnormalSpend)
	if !autoDisable || ev.ClientKeyID <= 0 {
		ev.ActionTaken = action
		a.SubmitRiskEvent(ev)
		return action
	}
	if err := a.disableKeyByRisk(ev); err != nil {
		// 禁用失败：仍按 alert 记事件，并注明失败原因便于管理员人工补处置
		ev.Detail = appendRiskDetail(ev.Detail, "auto_disable_error", err.Error())
		ev.ActionTaken = RiskActionAlert
		a.SubmitRiskEvent(ev)
		return action
	}
	ev.ActionTaken = RiskActionDisableKey
	a.SubmitRiskEvent(ev)
	return RiskActionDisableKey
}

// disableKeyByRisk 风控自动禁用该 Key（只改 enabled=0，不动金额/流水）
func (a *App) disableKeyByRisk(ev RiskEvent) error {
	if a.DB == nil {
		return errRiskNoDB
	}
	affected, _, err := a.DB.Exec("UPDATE client_keys SET enabled = 0 WHERE id = ? AND enabled <> 0", ev.ClientKeyID)
	if err != nil {
		return err
	}
	if affected > 0 {
		// 自动禁用必须留管理审计（§4.3）：写清「系统触发、规则类型、Key id」
		a.WriteAdminAudit(AdminAuditEntry{
			AdminUsername: "system:risk",
			Route:         "risk_auto_disable",
			Method:        "SYSTEM",
			TargetType:    "client_key",
			TargetID:      Itoa(ev.ClientKeyID),
			Result:        1,
			ClientIP:      ev.ClientIP,
			Detail:        riskEventBrief(ev),
		})
	}
	return nil
}

// riskBrief 事件摘要（写进审计 detail 与事件 detail 的兜底文本）
func riskEventBrief(ev RiskEvent) string {
	return "event_type=" + ev.EventType + " severity=" + Itoa(ev.Severity) +
		" key_id=" + Itoa(ev.ClientKeyID) + " user_id=" + Itoa(ev.UserID)
}

// appendRiskDetail 往 detail（JSON 文本）里追加一个键值；非法 JSON 时退化为纯文本
func appendRiskDetail(detail, key, val string) string {
	if detail == "" {
		detail = "{}"
	}
	m := map[string]any{}
	if err := json.Unmarshal([]byte(detail), &m); err != nil {
		m = map[string]any{"raw": detail}
	}
	m[key] = val
	b, err := json.Marshal(m)
	if err != nil {
		return detail
	}
	return string(b)
}

// riskEventJSON 把字段拼成 detail（脱敏后上下文）——供规则/路由拼装用
func riskEventJSON(m map[string]any) string {
	if len(m) == 0 {
		return "{}"
	}
	b, err := json.Marshal(m)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// ---- 队列消费与批量落库 ----

// start 惰性启动单个后台消费者（Atomic 保证只起一次）
func (q *riskQueue) start() {
	if q.started.Load() {
		return
	}
	if q.started.CompareAndSwap(false, true) {
		if q.stop == nil {
			q.stop = make(chan struct{})
		}
		go q.loop()
	}
}

// loop 攒批：凑满 riskBatchSize 或等满 riskFlushEvery 就刷一次
func (q *riskQueue) loop() {
	batch := make([]RiskEvent, 0, riskBatchSize)
	ticker := time.NewTicker(riskFlushEvery)
	defer ticker.Stop()
	flush := func() {
		if len(batch) == 0 {
			return
		}
		q.app.insertRiskEvents(batch)
		batch = batch[:0]
	}
	for {
		select {
		case ev := <-q.ch:
			batch = append(batch, ev)
			if len(batch) >= riskBatchSize {
				flush()
			}
		case <-ticker.C:
			flush()
		case <-q.stop:
			flush()
			return
		}
	}
}

// StopRiskQueue 停止队列并刷完剩余事件（进程退出/测试清理用；幂等）
func StopRiskQueue() {
	riskQ.stopOnce.Do(func() {
		if riskQ.stop != nil {
			close(riskQ.stop)
		}
	})
}

// insertRiskEvents 批量写入 risk_events（单条 INSERT，多值）
//
// 用多值 INSERT 而不是逐条 Exec：一批 64 条时往返次数从 64 降到 1。
// 写失败只记日志不重试——风控事件丢了可以再触发，但不能因为写库失败
// 反过来影响业务请求。
func (a *App) insertRiskEvents(batch []RiskEvent) {
	if a.DB == nil || len(batch) == 0 {
		return
	}
	var b strings.Builder
	b.WriteString("INSERT INTO risk_events (event_type, severity, user_id, client_key_id, source_id, " +
		"request_log_id, client_ip, detail, action_taken, created_at) VALUES ")
	args := make([]any, 0, len(batch)*10)
	for i, ev := range batch {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString("(?,?,?,?,?,?,?,?,?,?)")
		args = append(args, ev.EventType, ev.Severity,
			nullIfZero(ev.UserID), nullIfZero(ev.ClientKeyID), nullIfZero(ev.SourceID),
			nullIfZero64(ev.RequestLogID), ev.ClientIP, ev.Detail, ev.ActionTaken, ev.CreatedAt)
	}
	if _, _, err := a.DB.Exec(b.String(), args...); err != nil {
		log.Printf("[risk] 风险事件批量写入失败（%d 条，不影响业务）：%v", len(batch), err)
	}
}

// nullIfZero 0 写成 NULL（user_id / client_key_id / source_id 在表上是可空列）
func nullIfZero(v int) any {
	if v <= 0 {
		return nil
	}
	return v
}

// nullIfZero64 同 nullIfZero，用于 request_log_id
func nullIfZero64(v int64) any {
	if v <= 0 {
		return nil
	}
	return v
}

// errRiskNoDB 数据库不可用（供 ApplyRiskActions 区分「禁用失败原因」）
var errRiskNoDB = riskError("数据库不可用")

// riskError 风控包的轻量错误类型（避免为一个错误引入 errors 依赖）
type riskError string

func (e riskError) Error() string { return string(e) }
