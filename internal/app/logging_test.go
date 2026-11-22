// 请求日志落库回归测试。
//
// 背景（2026-11-22 实测发现并修复的真实缺陷）：
//   request_logs 有 3 个诊断列在库里是 NOT NULL
//     tool_calls_count / model_identity_changed / reasoning_content_stripped
//   而早期实现遇到「诊断袋为空」（= 相关质量开关没开，也就是默认状态）
//   一律写 NULL。于是整条 INSERT 报
//     1048 Column 'tool_calls_count' cannot be null
//   错误被 `if err != nil { return }` 静默吞掉：
//     → 请求成功，但一条日志都没有
//     → 后台日志页看起来像「根本没有请求」，实际每次都被数据库拒了
//
// 这个测试用「最小 LogParams」走真实数据库，专门守住这条路径：
// 只要默认状态（Quality == nil）下插不进去，测试就红。
package app

import "testing"

// TestLogRequest_DefaultQualityWrites 诊断开关全关（Quality=nil）时也必须成功落库
func TestLogRequest_DefaultQualityWrites(t *testing.T) {
	a := testApp(t)
	if a.DB == nil {
		t.Skip("no db")
	}

	const probe = "log-probe-default-quality"
	a.LogRequest(LogParams{
		Model:   probe,
		Success: true,
		HTTP:    200,
		// Quality 故意留 nil：这就是默认线上状态（所有质量开关关闭）
	})

	row, err := a.DB.QueryRow(
		"SELECT id, tool_calls_count, model_identity_changed, reasoning_content_stripped "+
			"FROM request_logs WHERE model = ? ORDER BY id DESC LIMIT 1", probe)
	if err != nil || row == nil {
		t.Fatalf("默认诊断状态下日志必须能落库，实际查不到（err=%v）。"+
			"历史缺陷：NOT NULL 诊断列被写成 NULL 导致整条 INSERT 失败", err)
	}
	// NOT NULL 列缺值应落 0，而不是让插入失败
	if got := intOf(row, "tool_calls_count"); got != 0 {
		t.Errorf("tool_calls_count 应为 0，实际 %d", got)
	}
	if got := intOf(row, "model_identity_changed"); got != 0 {
		t.Errorf("model_identity_changed 应为 0，实际 %d", got)
	}
	if got := intOf(row, "reasoning_content_stripped"); got != 0 {
		t.Errorf("reasoning_content_stripped 应为 0，实际 %d", got)
	}

	// 清理探针行，避免污染线上日志表
	a.DB.Exec("DELETE FROM request_logs WHERE model = ?", probe)
}

// TestLogRequest_WithQuality 诊断开关打开（Quality 有值）时同样落库，且值被写入
func TestLogRequest_WithQuality(t *testing.T) {
	a := testApp(t)
	if a.DB == nil {
		t.Skip("no db")
	}

	const probe = "log-probe-with-quality"
	a.LogRequest(LogParams{
		Model:   probe,
		Success: true,
		HTTP:    200,
		Quality: map[string]any{
			"tool_calls_count":          3,
			"model_identity_changed":    1,
			"reasoning_content_stripped": 2,
			"upstream_model":            "DeepSeek-V4.1-Flash",
		},
	})

	row, err := a.DB.QueryRow(
		"SELECT tool_calls_count, model_identity_changed, reasoning_content_stripped, upstream_model "+
			"FROM request_logs WHERE model = ? ORDER BY id DESC LIMIT 1", probe)
	if err != nil || row == nil {
		t.Fatalf("带诊断袋的日志必须能落库（err=%v）", err)
	}
	if got := intOf(row, "tool_calls_count"); got != 3 {
		t.Errorf("tool_calls_count 应为 3，实际 %d", got)
	}
	if got := intOf(row, "reasoning_content_stripped"); got != 2 {
		t.Errorf("reasoning_content_stripped 应为 2，实际 %d", got)
	}
	if got := strOf(row, "upstream_model"); got != "DeepSeek-V4.1-Flash" {
		t.Errorf("upstream_model 应为 DeepSeek-V4.1-Flash，实际 %q", got)
	}

	a.DB.Exec("DELETE FROM request_logs WHERE model = ?", probe)
}
