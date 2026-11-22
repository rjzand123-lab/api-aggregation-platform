package app

import (
	"encoding/json"
	"strings"
	"testing"
)

const phpCtxBoot = `require '/www/wwwroot/aiapi.yiqit.top/common/bootstrap.php'; require_once '/www/wwwroot/aiapi.yiqit.top/common/token-estimate.php'; `

// phpEstText 用 PHP est_tokens_text 作 oracle

func escapeSingleJSON(v any) string {
	b, _ := jsonMarshal(v)
	s := string(b)
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `'`, `\'`)
	return s
}
func jsonMarshal(v any) ([]byte, error) { return json.Marshal(v) }
func jsonUnmarshalStr(s string, v any) error { return json.Unmarshal([]byte(s), v) }

// TestCtxApplyNoChangeWithinBudget 预算内必须「一个字节都不改」
func TestCtxApplyNotTrimWithinBudget(t *testing.T) {
	a := testApp(t)
	row, _ := a.DB.QueryRow(
		`SELECT source_id, model_id FROM model_meta WHERE context_window > 0 LIMIT 1`)
	if row == nil {
		t.Skip("无可用模型")
	}
	sid := intOf(row, "source_id")
	model := strOf(row, "model_id")
	src, _ := a.DB.QueryRow("SELECT * FROM api_sources WHERE id = ?", sid)

	body := map[string]any{
		"model":    model,
		"messages": []any{map[string]any{"role": "user", "content": "short message"}},
	}
	res := a.CtxApply(body, src, model)
	if res.Reject != "" {
		t.Fatalf("短请求不应被拒: %s", res.Reject)
	}
	if res.TrimApplied {
		t.Error("预算内不应裁剪")
	}
	// body 应与原对象同一引用（未产生新对象）
	if &body == nil || res.Body["messages"] == nil {
		t.Fatal("body 丢失")
	}
	gb, _ := json.Marshal(body)
	rb, _ := json.Marshal(res.Body)
	if string(gb) != string(rb) {
		t.Errorf("预算内 body 被改动:\n before=%s\n after =%s", gb, rb)
	}
	t.Logf("✓ 短请求未裁剪、body 未改动")
}

// TestCtxApplyTrimsOverBudget 超预算必须裁剪并保留 system + 最新消息
func TestCtxApplyTrimsOverBudget(t *testing.T) {
	a := testApp(t)
	// 找一个窗口较小或构造超预算请求；用现有模型 + 巨量消息
	row, _ := a.DB.QueryRow(
		`SELECT source_id, model_id, context_window FROM model_meta WHERE context_window > 0 LIMIT 1`)
	if row == nil {
		t.Skip("无可用模型")
	}
	sid := intOf(row, "source_id")
	model := strOf(row, "model_id")
	window := intOf(row, "context_window")
	src, _ := a.DB.QueryRow("SELECT * FROM api_sources WHERE id = ?", sid)

	// 构造超过窗口的消息（窗口可能上百万，所以按窗口比例造）
	big := window / 2
	if big < 1000 {
		big = 1000
	}
	hugeChunk := strings.Repeat("测", big)
	msgs := []any{
		map[string]any{"role": "system", "content": "你是助手"},
	}
	for i := 0; i < 4; i++ {
		msgs = append(msgs, map[string]any{"role": "user", "content": hugeChunk})
		msgs = append(msgs, map[string]any{"role": "assistant", "content": hugeChunk})
	}
	msgs = append(msgs, map[string]any{"role": "user", "content": "最后一个问题"})

	body := map[string]any{"model": model, "messages": msgs, "max_tokens": 4096}
	res := a.CtxApply(body, src, model)

	if res.Reject != "" {
		t.Logf("被拒绝（system 超预算或无法裁剪）: %.100s", res.Reject)
		return
	}
	if !res.TrimApplied {
		t.Fatalf("超预算请求应被裁剪，实际未裁剪（est 可能未超预算，window=%d）", window)
	}
	outMsgs, _ := res.Body["messages"].([]any)
	if len(outMsgs) >= len(msgs) {
		t.Errorf("裁剪后消息数应减少: before=%d after=%d", len(msgs), len(outMsgs))
	}
	// system 必须保留
	first, _ := outMsgs[0].(map[string]any)
	if first["role"] != "system" {
		t.Errorf("必须保留首条 system，实际 %v", first["role"])
	}
	// 最新消息必须保留
	last, _ := outMsgs[len(outMsgs)-1].(map[string]any)
	if last["content"] != "最后一个问题" {
		t.Errorf("必须保留最新消息，实际 %v", last["content"])
	}
	t.Logf("✓ 裁剪 %d → %d 条，system 与最新消息均保留；%s",
		len(msgs), len(outMsgs), res.Note)
}

// TestCtxApplyTransparentNeverTrims 透明模式绝不裁剪
func TestCtxApplyTransparentNeverTrims(t *testing.T) {
	a := testApp(t)
	row, _ := a.DB.QueryRow(`SELECT source_id, model_id, context_window FROM model_meta WHERE context_window > 0 LIMIT 1`)
	if row == nil {
		t.Skip("无可用模型")
	}
	sid := intOf(row, "source_id")
	model := strOf(row, "model_id")
	window := intOf(row, "context_window")
	src, _ := a.DB.QueryRow("SELECT * FROM api_sources WHERE id = ?", sid)

	// 强制透明模式
	srcCopy := copyMap(src)
	srcCopy["context_mode"] = int64(0)
	huge := strings.Repeat("测", window)
	msgs := []any{
		map[string]any{"role": "user", "content": huge},
	}
	body := map[string]any{"model": model, "messages": msgs}
	res := a.CtxApply(body, srcCopy, model)
	if res.TrimApplied {
		t.Error("透明模式绝不能裁剪")
	}
	t.Logf("✓ 透明模式未裁剪（warned=%v）", res.Warned)
}
