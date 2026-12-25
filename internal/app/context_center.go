// 上下文预算与裁剪中心（阶段 5.3/5.4）：ContextBudget 把窗口/输入限制/输出限制/思考预算/
// 安全余量分开算（不把 context_window 当输入限制，缺失记 Incomplete）；裁剪默认 reject，
// 仅 CtxTrimAuthorized 授权才从最早非 system 消息裁剪并写 TrimInfo。
package app

import (
	"context"
	"math"
)

// MessageRange 一次裁剪中被删除消息的下标区间（含 Start、不含 End，按下标）
type MessageRange struct {
	Start int
	End   int
	Role  string
}

// TrimInfo 任何裁剪的可追踪信息（不存正文，只存条数与下标）
type TrimInfo struct {
	BeforeMessages int
	AfterMessages  int
	BeforeTokens   int64
	AfterTokens    int64
	RemovedRanges  []MessageRange
	Reason         string // "overflow" | "admin_trim"
	Authorized     bool
}

// ContextBudget 上下文预算的完整分解
type ContextBudget struct {
	Window         int
	InputLimit     int
	OutputLimit    int
	ThinkingBudget int
	SafetyMargin   int
	Available      int
	Chosen         int
	Strategy       string // "reject" | "trim" | "clamp_param"
	TrimInfo       *TrimInfo
	Incomplete     string
}

// 预算诊断标记（写 Incomplete，便于排查「这个数字哪来的」）
const (
	// CtxBudgetIncomplete 能力未知（窗口与输入限制都读不到）
	CtxBudgetIncomplete = "context_budget_incomplete"
	// ctxBudgetInputFallback 没有 max_input_tokens，InputLimit 退回窗口值
	ctxBudgetInputFallback = "context_budget_input_limit_fallback"
)

// ctxBodyMessages 取请求体的 messages 列表（不是列表时返回 nil）
func ctxBodyMessages(body map[string]any) []any {
	if body == nil {
		return nil
	}
	msgs, _ := body["messages"].([]any)
	return msgs
}

// ctxBodySystem 把请求体里的 system 字段（OpenAI 扩展 / Anthropic 入向已转成首条消息）
// 与本文件约定「systemText」口径对齐：只取顶级 system 字符串，没有则为空。
// 消息里的 system 角色仍由 EstimateTokens 按消息计入，不在这里重复。
func ctxBodySystem(body map[string]any) string {
	if body == nil {
		return ""
	}
	if s, ok := body["system"].(string); ok {
		return s
	}
	return ""
}

// ctxBodyThinkingBudget 读取请求体显式声明的思考预算（只读）：支持
// thinking.budget_tokens / thinking_budget / reasoning.max_tokens 三种写法。
func ctxBodyThinkingBudget(body map[string]any) int {
	if body == nil {
		return 0
	}
	if th, ok := body["thinking"].(map[string]any); ok {
		if n, ok := toIntStrict(th["budget_tokens"]); ok && n > 0 {
			return n
		}
	}
	if n, ok := toIntStrict(body["thinking_budget"]); ok && n > 0 {
		return n
	}
	if rc, ok := body["reasoning"].(map[string]any); ok {
		if n, ok := toIntStrict(rc["max_tokens"]); ok && n > 0 {
			return n
		}
	}
	return 0
}

// computeContextBudget 计算本次请求的上下文预算分解
//
// 判定顺序固定：模型能力 → OutputLimit → ThinkingBudget → SafetyMargin → Available。
// 不依赖数据库：a.DB 为 nil 时能力读不到，按「未知」处理并给保守预算。
func (a *App) computeContextBudget(src map[string]any, model string, body map[string]any, mode int) ContextBudget {
	b := ContextBudget{Strategy: "reject"}

	// ① 读模型能力（别名感知；读不到就是 nil=未知，不当 0）
	windowPtr := a.ModelCapIntFor(src, model, "context_window")
	inputPtr := a.ModelCapIntFor(src, model, "max_input_tokens")
	maxOutPtr := a.ModelCapIntFor(src, model, "max_output_tokens")

	window := 0
	if windowPtr != nil && *windowPtr > 0 {
		window = *windowPtr
	}
	// InputLimit 优先取 max_input_tokens；读不到才退回 context_window。
	// 两个字段分开记录：窗口是标称能力，输入限制是本请求真正可用的输入上界。
	inputLimit := 0
	if inputPtr != nil && *inputPtr > 0 {
		inputLimit = *inputPtr
	} else if window > 0 {
		inputLimit = window
		b.addIncomplete(ctxBudgetInputFallback)
	}
	modelMaxOut := 0
	if maxOutPtr != nil && *maxOutPtr > 0 {
		modelMaxOut = *maxOutPtr
	}
	b.Window = window
	b.InputLimit = inputLimit

	// 能力未知（窗口与输入限制都读不到）：记不完整并给保守预算，绝不 panic
	if window <= 0 && inputLimit <= 0 {
		b.addIncomplete(CtxBudgetIncomplete)
	}

	// ② OutputLimit：客户端三字段与模型 max_output_tokens 取 min，再套硬上限/兜底
	clientMax := 0
	for _, f := range []string{"max_tokens", "max_completion_tokens", "max_output_tokens"} {
		if v, ok := body[f]; ok && v != nil {
			if n, ok := toIntStrict(v); ok && n > clientMax {
				clientMax = n
			}
		}
	}
	out := modelMaxOut
	if clientMax > 0 && (out <= 0 || clientMax < out) {
		out = clientMax
	}
	if out <= 0 {
		out = CtxFallbackMaxOutput // 两边都没声明时的通用兜底（保守）
	}
	if out > CtxMaxOutputCap {
		out = CtxMaxOutputCap
	}
	b.OutputLimit = out

	// ③ ThinkingBudget：只读取请求体显式值，不新增语义
	b.ThinkingBudget = ctxBodyThinkingBudget(body)

	// ④ 预算基数与安全余量
	// 与旧 CtxBudgetFor 一致：protect 模式基数用 floor(window*0.6)，5% 余量按基数取整。
	base := window
	if mode == CtxProtect && window > 0 {
		base = int(math.Floor(float64(window) * CtxProtectRatio))
	}
	// 可用输入上界：窗口基数与实际输入限制取更严的一端
	availBase := base
	if inputLimit > 0 && (availBase <= 0 || inputLimit < availBase) {
		availBase = inputLimit
	}
	safety := 0
	if base > 0 {
		safety = int(math.Floor(float64(base) * CtxSafetyMargin))
	}
	b.SafetyMargin = safety

	// ⑤ Available 与旧公式同一口径：floor(base - 输出 - 思考 - base*5%)
	if availBase > 0 {
		avail := int(math.Floor(float64(availBase) - float64(out) - float64(b.ThinkingBudget) - float64(base)*CtxSafetyMargin))
		if avail < 0 {
			avail = 0
		}
		b.Available = avail
	} else {
		// 窗口未知：给 conservative=0（CtxApply 据此放行，不误拒）
		b.Available = 0
	}
	// 默认拒绝策略：Chosen 先等于 Available；授权裁剪后由裁剪逻辑更新
	b.Chosen = b.Available
	return b
}

// addIncomplete 追加一个不完整诊断标记（逗号分隔，幂等）
func (b *ContextBudget) addIncomplete(code string) {
	if code == "" {
		return
	}
	if b.Incomplete == "" {
		b.Incomplete = code
		return
	}
	if hasIncompleteCode(b.Incomplete, code) {
		return
	}
	b.Incomplete += "," + code
}

// hasIncompleteCode 诊断串里是否已有某标记
func hasIncompleteCode(s, code string) bool {
	for i := 0; i+len(code) <= len(s); i++ {
		if s[i:i+len(code)] == code {
			end := i + len(code)
			if (i == 0 || s[i-1] == ',') && (end == len(s) || s[end] == ',') {
				return true
			}
		}
	}
	return false
}

// CtxTrimAuthorized 统一授权入口：密钥 trim_accept=1 允许、=0 拒绝、=-1/缺省跟随全局
// settings.context_trim_accept；context_guard_mode 不参与判定。
func (a *App) CtxTrimAuthorized(key map[string]any) bool {
	if key != nil {
		if v, ok := key["trim_accept"]; ok && v != nil {
			switch intOf(key, "trim_accept") {
			case 1:
				return true
			case 0:
				return false
			}
		}
	}
	return a.CtxTrimAccepted()
}

// ---- 调用链上的授权来源（ctxOverflowTrimRetry 用） ----

// ctxTrimKeyCtxKey ctx 里的「密钥级裁剪偏好」键（测试与未来接线可注入）
type ctxTrimKeyCtxKey struct{}

// WithCtxTrimKey 把密钥级裁剪偏好（client_keys 行或至少 trim_accept 键）放进 ctx
func WithCtxTrimKey(ctx context.Context, key map[string]any) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if key == nil {
		return ctx
	}
	return context.WithValue(ctx, ctxTrimKeyCtxKey{}, key)
}

// ctxTrimKeyFromContext 取 ctx 注入的密钥级裁剪偏好
func ctxTrimKeyFromContext(ctx context.Context) (map[string]any, bool) {
	if ctx == nil {
		return nil, false
	}
	if v, ok := ctx.Value(ctxTrimKeyCtxKey{}).(map[string]any); ok && v != nil {
		return v, true
	}
	return nil, false
}

// ctxTrimKeyForRetry 从调用链取得密钥级裁剪偏好（用于上游超限重试前的授权）
//
// 优先 ctx 注入；否则经占位日志行 id 回查 request_logs.client_key_id，
// 再读 client_keys.trim_accept。拿不到返回 (nil,false)——调用方必须保守拒绝。
func (a *App) ctxTrimKeyForRetry(ctx context.Context) (map[string]any, bool) {
	if key, ok := ctxTrimKeyFromContext(ctx); ok {
		return key, true
	}
	pid := PendingLogIDFrom(ctx)
	if pid <= 0 || a.DB == nil {
		return nil, false
	}
	row, err := a.DB.QueryRow("SELECT client_key_id FROM request_logs WHERE id = ? LIMIT 1", pid)
	if err != nil || row == nil {
		return nil, false
	}
	ckid := intOf(row, "client_key_id")
	if ckid <= 0 {
		return nil, false
	}
	krow, err := a.DB.QueryRow("SELECT trim_accept FROM client_keys WHERE id = ? LIMIT 1", ckid)
	if err != nil || krow == nil {
		return nil, false
	}
	return map[string]any{"trim_accept": intOf(krow, "trim_accept")}, true
}
