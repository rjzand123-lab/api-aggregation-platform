// 质量诊断体系测试（模块 B/C/D/E）
//
// 重点验证「开关语义」而不只是「函数能跑」：
//   - protocol_validate=0 只记录不拦截；=1 才拦截非法 tool 配对
//   - param_guard=0 不拒绝；=1 且能力明确不支持才拒绝（NULL 未知要透传）
//   - response_integrity 的七类状态判定边界
package app

import (
	"strings"
	"testing"
	"time"

	"aiapigo/internal/config"
)

// qualityTestApp 构造一个开关可控的 App（不依赖数据库，用手工注入的 settings）
func qualityTestApp(t *testing.T, settings map[string]string) *App {
	t.Helper()
	dir := t.TempDir()
	a := &App{Cfg: &config.Config{RuntimeDir: dir}, loc: time.Local, l1: newTTLCache()}
	// 用 L1 缓存注入设置值：SettingGet 会先查 L1
	for k, v := range settings {
		a.l1.set("setting:"+k, v, time.Hour)
	}
	return a
}

// ---------------------------------------------------------------- 模块 C

func msg(role string, extra map[string]any) map[string]any {
	m := map[string]any{"role": role}
	for k, v := range extra {
		m[k] = v
	}
	return m
}

func TestProtocolDetectsOrphanToolCall(t *testing.T) {
	a := qualityTestApp(t, map[string]string{"quality_log_fields": "1"})

	// tool 消息的 tool_call_id 没有对应的 tool_calls
	body := map[string]any{"messages": []any{
		msg("user", map[string]any{"content": "hi"}),
		msg("tool", map[string]any{"tool_call_id": "call_xxx", "content": "result"}),
	}}
	rules := a.ProtocolValidate(body, nil)
	found := false
	for _, r := range rules {
		if r == RuleToolCallOrphan {
			found = true
		}
	}
	if !found {
		t.Fatalf("应检测到 tool_call_orphan，得到 %v", rules)
	}
}

func TestProtocolNoOrphanWhenPaired(t *testing.T) {
	a := qualityTestApp(t, map[string]string{"quality_log_fields": "1"})

	body := map[string]any{"messages": []any{
		msg("user", map[string]any{"content": "hi"}),
		msg("assistant", map[string]any{"tool_calls": []any{
			map[string]any{"id": "call_1", "function": map[string]any{
				"name": "f", "arguments": `{"a":1}`}},
		}}),
		msg("tool", map[string]any{"tool_call_id": "call_1", "content": "ok"}),
	}}
	rules := a.ProtocolValidate(body, nil)
	for _, r := range rules {
		if r == RuleToolCallOrphan {
			t.Fatalf("配对完整不该报 orphan，得到 %v", rules)
		}
	}
}

func TestProtocolEnforceOnlyWhenSwitchOn(t *testing.T) {
	msgs := []any{
		msg("tool", map[string]any{"tool_call_id": "missing", "content": "x"}),
	}
	rules := []string{RuleToolCallOrphan}

	// 开关关闭：只记录，不拦截
	aOff := qualityTestApp(t, map[string]string{"protocol_validate": "0"})
	if rej := aOff.ProtocolEnforceReject(rules, msgs); rej != "" {
		t.Fatalf("开关关闭时不该拦截，得到 %q", rej)
	}

	// 开关打开：拦截且文案可操作
	aOn := qualityTestApp(t, map[string]string{"protocol_validate": "1"})
	rej := aOn.ProtocolEnforceReject(rules, msgs)
	if rej == "" {
		t.Fatalf("开关打开时应拦截")
	}
	if !contains(rej, "tool_call_id") {
		t.Fatalf("拦截文案应指出具体问题，得到 %q", rej)
	}
}

func TestProtocolEnforceIgnoresNonOrphanRules(t *testing.T) {
	// 只有 tool_call_orphan 会升级为拦截；其他规则永远只记录
	aOn := qualityTestApp(t, map[string]string{"protocol_validate": "1"})
	rules := []string{RuleToolArgsEmpty, RuleAssistantEmpty, RuleSystemLost}
	if rej := aOn.ProtocolEnforceReject(rules, []any{}); rej != "" {
		t.Fatalf("非 orphan 规则不该拦截，得到 %q", rej)
	}
}

func TestProtocolDetectsDuplicateToolCallID(t *testing.T) {
	a := qualityTestApp(t, map[string]string{"quality_log_fields": "1"})
	dup := map[string]any{"id": "call_same", "function": map[string]any{
		"name": "f", "arguments": "{}"}}
	body := map[string]any{"messages": []any{
		msg("assistant", map[string]any{"tool_calls": []any{dup}}),
		msg("assistant", map[string]any{"tool_calls": []any{dup}}),
	}}
	rules := a.ProtocolValidate(body, nil)
	if !contains(stringsJoin(rules), RuleToolCallIDDup) {
		t.Fatalf("应检测到 tool_call_id_dup，得到 %v", rules)
	}
}

func TestProtocolDetectsInvalidArguments(t *testing.T) {
	a := qualityTestApp(t, map[string]string{"quality_log_fields": "1"})
	body := map[string]any{"messages": []any{
		msg("assistant", map[string]any{"tool_calls": []any{
			map[string]any{"id": "c1", "function": map[string]any{
				"name": "f", "arguments": "{not valid json"}},
		}}),
	}}
	rules := a.ProtocolValidate(body, nil)
	if !contains(stringsJoin(rules), RuleToolArgsInvalid) {
		t.Fatalf("应检测到 tool_args_invalid，得到 %v", rules)
	}
}

func TestProtocolDetectsSystemLost(t *testing.T) {
	original := map[string]any{"messages": []any{
		msg("system", map[string]any{"content": "sys"}),
		msg("user", map[string]any{"content": "hi"}),
	}}
	after := []any{msg("user", map[string]any{"content": "hi"})}
	rules := protocolCompareRoles(original, after)
	if !contains(stringsJoin(rules), RuleSystemLost) {
		t.Fatalf("应检测到 system_lost，得到 %v", rules)
	}
}

func TestProtocolDeveloperTreatedAsSystem(t *testing.T) {
	// developer 视同 system：转换后变成 system 不该报 system_lost
	original := map[string]any{"messages": []any{
		msg("developer", map[string]any{"content": "sys"}),
		msg("user", map[string]any{"content": "hi"}),
	}}
	after := []any{
		msg("system", map[string]any{"content": "sys"}),
		msg("user", map[string]any{"content": "hi"}),
	}
	rules := protocolCompareRoles(original, after)
	if contains(stringsJoin(rules), RuleSystemLost) {
		t.Fatalf("developer→system 不该报 system_lost，得到 %v", rules)
	}
}

func TestProtocolSkipsWhenAllSwitchesOff(t *testing.T) {
	// quality_log_fields=0 且 protocol_validate=0：整段跳过（零开销）
	a := qualityTestApp(t, map[string]string{
		"quality_log_fields": "0", "protocol_validate": "0",
	})
	body := map[string]any{"messages": []any{
		msg("tool", map[string]any{"tool_call_id": "missing"}),
	}}
	if rules := a.ProtocolValidate(body, nil); len(rules) != 0 {
		t.Fatalf("两开关全关时应跳过校验，得到 %v", rules)
	}
}

// ---------------------------------------------------------------- 模块 D

func TestParamProfileFormat(t *testing.T) {
	body := map[string]any{
		"thinking":         map[string]any{"type": "enabled"},
		"max_tokens":       1000,
		"tools":            []any{map[string]any{"type": "function"}},
		"reasoning_effort": "high",
		"tool_choice":      "auto",
	}
	got := ParamProfile(body, ThinkingModeOn)
	for _, want := range []string{"think:1", "thinkmode:1", "maxtok:1000", "tools:keep", "effort:high", "tc:1"} {
		if !contains(got, want) {
			t.Errorf("档案应含 %q，得到 %q", want, got)
		}
	}
}

func TestParamProfileNoTools(t *testing.T) {
	got := ParamProfile(map[string]any{}, ThinkingModeAuto)
	if !contains(got, "think:0") {
		t.Errorf("无 thinking 时应记 think:0，得到 %q", got)
	}
	if !contains(got, "tools:none") {
		t.Errorf("无 tools 时应记 tools:none，得到 %q", got)
	}
}

func TestParamProfileTruncated(t *testing.T) {
	// 档案列宽 191，超长必须截断（否则 INSERT 失败）
	body := map[string]any{
		"max_tokens":       1,
		"reasoning_effort": "x" + stringsRepeat("y", 500),
	}
	got := ParamProfile(body, 0)
	if len([]rune(got)) > 191 {
		t.Fatalf("档案应截到 191 字符，实际 %d", len([]rune(got)))
	}
}

func TestParamGuardOffNeverRejects(t *testing.T) {
	a := qualityTestApp(t, map[string]string{"param_guard": "0"})
	body := map[string]any{"tools": []any{map[string]any{"type": "function"}}}
	if r := a.ParamGuardRejectReason(body, map[string]any{"id": 1}, "m"); r != "" {
		t.Fatalf("开关关闭时不该拒绝，得到 %q", r)
	}
}

func TestParamGuardNoToolsNeverRejects(t *testing.T) {
	a := qualityTestApp(t, map[string]string{"param_guard": "1"})
	if r := a.ParamGuardRejectReason(map[string]any{}, map[string]any{"id": 1}, "m"); r != "" {
		t.Fatalf("无 tools 时不该拒绝，得到 %q", r)
	}
}

func TestParamGuardUnknownCapabilityPassesThrough(t *testing.T) {
	// 能力 NULL（未知）按 P4 透传，绝不拒绝。
	// 这里用不存在的源+模型，ModelCapInt 返回 nil（未知）→ 必须放行。
	a := qualityTestApp(t, map[string]string{"param_guard": "1"})
	body := map[string]any{"tools": []any{map[string]any{"type": "function"}}}
	if r := a.ParamGuardRejectReason(body, map[string]any{"id": 999999}, "no-such-model"); r != "" {
		t.Fatalf("能力未知时应透传，得到 %q", r)
	}
}

// ---------------------------------------------------------------- 模块 E

func TestResponseStateClassify(t *testing.T) {
	a := qualityTestApp(t, nil)
	cases := []struct {
		name string
		in   ResponseStateInput
		want string
	}{
		{"正常成功", ResponseStateInput{OK: true, HTTP: 200}, RespOK},
		{"成功但零输出", ResponseStateInput{OK: true, HTTP: 200, NoContent: true}, RespEmpty},
		{"连接失败", ResponseStateInput{OK: false, HTTP: 0}, RespTransport},
		{"2xx 错误信封", ResponseStateInput{OK: false, HTTP: 200, Body: `{"error":{"message":"x"}}`}, RespErrEnvelope},
		{"2xx 业务错误码", ResponseStateInput{OK: false, HTTP: 200, Body: "code 4026 quota"}, RespErrEnvelope},
		{"2xx 解析失败", ResponseStateInput{OK: false, HTTP: 200, Body: "garbage"}, RespParseFailed},
		{"上游 500", ResponseStateInput{OK: false, HTTP: 500}, RespHTTPError},
		{"客户端断开", ResponseStateInput{OK: false, HTTP: 500, Stream: true, ClientAborted: true}, RespClientAbort},
		{"成功时客户端断开不算", ResponseStateInput{OK: true, HTTP: 200, Stream: true, ClientAborted: true}, RespOK},
	}
	for _, c := range cases {
		if got := a.ResponseStateClassify(c.in); got != c.want {
			t.Errorf("%s：期望 %q，得到 %q", c.name, c.want, got)
		}
	}
}

func TestResponseIsErrorEnvelope(t *testing.T) {
	if !ResponseIsErrorEnvelope(`{"error":"boom"}`, "") {
		t.Fatalf("含 error 字段应判为错误信封")
	}
	if !ResponseIsErrorEnvelope("", "4026") {
		t.Fatalf("含已知错误码应判为错误信封")
	}
	if ResponseIsErrorEnvelope(`{"choices":[]}`, "") {
		t.Fatalf("正常响应不该判为错误信封")
	}
	// 数字出现在无关上下文里不该误判（如 token 数 140261）
	if ResponseIsErrorEnvelope("total_tokens: 1402610", "") {
		t.Fatalf("1402610 里的数字不该命中 4026 等错误码")
	}
}

// ---------------------------------------------------------------- 诊断袋

func TestQualityBagWhitelistOnly(t *testing.T) {
	a := qualityTestApp(t, map[string]string{"quality_log_fields": "1"})
	q := a.NewQualityBag()
	q.Set(map[string]any{
		"finish_reason":     "stop",
		"not_a_real_column": "x", // 白名单外，必须丢弃
	})
	if q.Get("finish_reason") != "stop" {
		t.Fatalf("白名单列应写入")
	}
	if q.Get("not_a_real_column") != nil {
		t.Fatalf("白名单外的键必须丢弃")
	}
	snap := q.Snapshot()
	if _, ok := snap["not_a_real_column"]; ok {
		t.Fatalf("快照不该含白名单外的键")
	}
}

func TestQualityBagDisabledWritesNothing(t *testing.T) {
	a := qualityTestApp(t, map[string]string{"quality_log_fields": "0"})
	q := a.NewQualityBag()
	q.Set(map[string]any{"finish_reason": "stop"})
	if q.Get("finish_reason") != nil {
		t.Fatalf("开关关闭时不该写入")
	}
}

func TestQualityBagToolCallsTakesMax(t *testing.T) {
	a := qualityTestApp(t, map[string]string{"quality_log_fields": "1"})
	q := a.NewQualityBag()
	q.ToolCalls(3)
	q.ToolCalls(1) // 小值不覆盖
	if q.Get("tool_calls_count") != 3 {
		t.Fatalf("应取最大值 3，得到 %v", q.Get("tool_calls_count"))
	}
	q.ToolCalls(5)
	if q.Get("tool_calls_count") != 5 {
		t.Fatalf("更大值应覆盖，得到 %v", q.Get("tool_calls_count"))
	}
}

func TestQualityBagAttemptCounts(t *testing.T) {
	a := qualityTestApp(t, map[string]string{"quality_log_fields": "1"})
	q := a.NewQualityBag()
	q.Attempt()
	q.Attempt()
	if q.Get("attempt_count") != 2 {
		t.Fatalf("尝试次数应为 2，得到 %v", q.Get("attempt_count"))
	}
}

func TestQualityBagFinishIgnoresEmpty(t *testing.T) {
	a := qualityTestApp(t, map[string]string{"quality_log_fields": "1"})
	q := a.NewQualityBag()
	q.Finish("stop")
	q.Finish("") // 空值不覆盖已有值
	if q.Get("finish_reason") != "stop" {
		t.Fatalf("空 finish 不该覆盖已有值，得到 %v", q.Get("finish_reason"))
	}
}

func TestQualitySnapshotHasAllColumns(t *testing.T) {
	a := qualityTestApp(t, map[string]string{"quality_log_fields": "1"})
	q := a.NewQualityBag()
	q.Set(map[string]any{"finish_reason": "stop"})
	snap := q.Snapshot()
	// 快照必须含全部白名单列（保证 INSERT 字段集合恒定）
	for _, c := range QualityColumns() {
		if _, ok := snap[c]; !ok {
			t.Errorf("快照缺少列 %q", c)
		}
	}
}

// ---------------------------------------------------------------- 小工具

// stringsJoin 复用既有测试辅助（contains / stringsRepeat 包内已有）
func stringsJoin(a []string) string { return strings.Join(a, ",") }
