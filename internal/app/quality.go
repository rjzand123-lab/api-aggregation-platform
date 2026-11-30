// 模型质量保障：开关读取与诊断收集器
//
// 对应 PHP common/quality-config.php + common/quality-record.php。
//
// 六个模块开关（0 = 现有行为，1 = 新行为）：
//
//	context_guard_mode        0 透明 / 1 平衡 / 2 保护（模块 A；源/模型可覆盖）
//	context_guard_warn_tokens 超此估算 token 数即记录告警（透明模式下唯一动作）
//	model_identity_guard      0 记录 only / 1 记录 + 阻断非法换模型（模块 B）
//	protocol_validate         0 记录 / 1 记录 + 拦截非法 tool 配对（模块 C）
//	param_guard               0 现有策略 / 1 分级策略（P3 拒绝）（模块 D）
//	response_integrity        0 不落状态 / 1 五类状态落库（模块 E）
//	quality_log_fields        0 不写**纯统计**诊断列 / 1 全写（功能驱动列不受其约束，见 QualityFeatureDrivenColumns）
//
// 性能红线：所有开关在单次请求内只读一次（进程内 TTL 缓存），不产生重复查询。
package app

// 上下文模式常量（0 透明 / 1 平衡 / 2 保护），供各模块共用
const (
	CtxTransparentMode = 0
	CtxBalanceMode     = 1
	CtxProtectMode     = 2
)

// QualityDefaults 开关默认值：全部默认「不改变现有行为」
func QualityDefaults() map[string]string {
	return map[string]string{
		"context_guard_mode":        "0",
		"context_guard_warn_tokens": "200000",
		// 「接受降智」全局兜底：0 = 不裁剪（默认安全）。
		// 密钥级 trim_accept 可覆盖：-1 跟随此值 / 0 拒绝 / 1 接受。
		// 默认 0 的理由：不表态的用户应当得到「历史不被删除」的保护，
		// 想要裁剪的人自己到密钥里开。
		"context_trim_accept":  "0",
		"model_identity_guard": "0",
		"protocol_validate":    "0",
		"param_guard":          "0",
		"response_integrity":   "0",
		"quality_log_fields":   "1",
	}
}

// QualitySwitch 读取单个开关
//
// 库未就绪/键不存在时返回设计默认值，绝不让开关失效于异常。
func (a *App) QualitySwitch(key string) string {
	def := "0"
	if d, ok := QualityDefaults()[key]; ok {
		def = d
	}
	return a.SettingGet(key, def)
}

// QualityFlag 开关是否等于预期值（默认按 "1" 判断）
func (a *App) QualityFlag(key string, expect ...string) bool {
	want := "1"
	if len(expect) > 0 {
		want = expect[0]
	}
	return a.QualitySwitch(key) == want
}

// QualityInt 读取整数型开关（越界/非数字回落默认值）
func (a *App) QualityInt(key string, min, max int) int {
	v := intOf(map[string]any{"v": a.QualitySwitch(key)}, "v")
	if v < min || v > max {
		def := 0
		if d, ok := QualityDefaults()[key]; ok {
			def = intOf(map[string]any{"v": d}, "v")
		}
		return def
	}
	return v
}

// QualityLogEnabled 是否写诊断列（quality_log_fields，默认 1）
func (a *App) QualityLogEnabled() bool {
	return a.QualityFlag("quality_log_fields")
}

// QualityAnyGuard 是否有任何「会读模型能力/做结构校验」的开关被打开
//
// 用于跳过未启用模块的开销（只落诊断列时不需要读 model_meta 能力）。
func (a *App) QualityAnyGuard() bool {
	return a.QualitySwitch("context_guard_mode") != "0" ||
		a.QualityFlag("param_guard") ||
		a.QualityFlag("protocol_validate")
}

// ---------------------------------------------------------------- 诊断收集器

// QualityColumns / QualityFeatureDrivenColumns 见 quality_fields.go
// （列白名单与「功能驱动 vs 纯统计」分类放在一起，便于同步维护）

// QualityBag 请求内诊断袋
//
// 每次请求新建一个实例，随请求结束丢弃——不用包级变量，
// 因为 Go 的 handler 是并发的，包级变量会串味（PHP 每请求独立进程才敢用 static）。
type QualityBag struct {
	app  *App
	vals map[string]any
}

// NewQualityBag 创建诊断袋
func (a *App) NewQualityBag() *QualityBag {
	return &QualityBag{app: a, vals: map[string]any{}}
}

// Set 合并写入诊断字段（只接受白名单列；未知键静默丢弃）
//
// quality_log_fields=0 时**只挡纯统计字段**（2026-11-29 修复）。
//
// 历史缺陷：旧实现开头一句
//
//	if q == nil || !q.app.QualityLogEnabled() { return }
//
// 把整个诊断袋都挡掉了。于是管理员为了省日志体积关掉 quality_log_fields=0，
// 同时打开 response_integrity=1 想做响应完整性排查，response_state 却永远
// 落不了库 —— 一个纯日志开关静默废掉了整个功能开关的效果。
//
// 现在按字段分类判断（分类依据见 QualityFeatureDrivenColumns）：
//   - 功能开关驱动的字段：无视 quality_log_fields，功能开着就写
//   - 纯统计字段：仍受 quality_log_fields 约束，保持原有「关掉即不采集」行为
func (q *QualityBag) Set(patch map[string]any) {
	if q == nil {
		return
	}
	logEnabled := q.app.QualityLogEnabled()
	allow := map[string]bool{}
	for _, c := range QualityColumns() {
		allow[c] = true
	}
	for k, v := range patch {
		if !allow[k] {
			continue
		}
		if !logEnabled && !QualityFeatureDriven(k) {
			continue
		}
		q.vals[k] = v
	}
}

// Get 读取单个诊断字段（未设置返回 nil）
func (q *QualityBag) Get(key string) any {
	if q == nil {
		return nil
	}
	return q.vals[key]
}

// Attempt 上游尝试次数 +1（每次真正发出上游请求计一次，含换号/换源重试）
func (q *QualityBag) Attempt() {
	if q == nil || !q.app.QualityLogEnabled() {
		return
	}
	q.vals["attempt_count"] = intOf(map[string]any{"v": q.vals["attempt_count"]}, "v") + 1
}

// Finish 记录结束原因（stop/length/tool_calls…）；空值不覆盖已有值
func (q *QualityBag) Finish(fr string) {
	if q == nil || fr == "" {
		return
	}
	q.Set(map[string]any{"finish_reason": truncateRunes(fr, 32)})
}

// ToolCalls 记录响应中的工具调用个数（取本次最大值，避免多帧重复累加失真）
func (q *QualityBag) ToolCalls(n int) {
	if q == nil || n <= 0 {
		return
	}
	prev := intOf(map[string]any{"v": q.Get("tool_calls_count")}, "v")
	if n > prev {
		q.Set(map[string]any{"tool_calls_count": n})
	}
}

// State 记录响应状态（五类状态标签）
func (q *QualityBag) State(state string) {
	if q == nil {
		return
	}
	q.Set(map[string]any{"response_state": truncateRunes(state, 32)})
}

// Snapshot 落库用快照：补齐未设置列的默认值，保证 INSERT 字段集合恒定
func (q *QualityBag) Snapshot() map[string]any {
	out := map[string]any{}
	if q == nil {
		for _, c := range QualityColumns() {
			out[c] = nil
		}
		return out
	}
	for _, c := range QualityColumns() {
		if v, ok := q.vals[c]; ok {
			out[c] = v
		} else {
			out[c] = nil
		}
	}
	return out
}
