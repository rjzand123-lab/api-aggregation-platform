// Token 估算器（tokenest.go）与估算入口的专项测试。
package app

import (
	"math"
	"strings"
	"testing"
	"time"
)

// oldEstTokensText 旧实现口径（直接用 tokensFrom，不经过系数表），用于对拍。
func oldEstTokensText(s string) int {
	var t tokCounter
	t.add(s)
	return tokensFrom(t.chars, t.bytes, nil)
}

// oldEstTokensMessage 旧实现口径：只计文本 + 结构开销
func oldEstTokensMessage(m any) int {
	mm, ok := m.(map[string]any)
	if !ok {
		return 0
	}
	var t tokCounter
	addMessageText(mm, &t)
	return tokensFrom(t.chars, t.bytes, nil) + TokenMsgOverhead
}

// oldEstTokensMessages 旧实现口径的一组消息
func oldEstTokensMessages(msgs []any) int {
	n := 0
	for _, m := range msgs {
		n += oldEstTokensMessage(m)
	}
	return n
}

// oldEstTokensTools 旧实现口径的 tools（JSON 字节 / 4 向上取整）
func oldEstTokensTools(tools any) int {
	if tools == nil {
		return 0
	}
	b, err := encodeJSON(tools)
	if err != nil {
		return 0
	}
	return int(math.Ceil(float64(len(b)) / 4.0))
}

func estTestMsg(role, content string) map[string]any {
	return map[string]any{"role": role, "content": content}
}

// TestEstTokenPureTextMatchesOld 纯文本 CJK/ASCII/混合与旧实现逐字一致
func TestEstTokenPureTextMatchesOld(t *testing.T) {
	resetEstCache()
	defer resetEstCache()
	for _, s := range []string{"", "abc", "中文写一段话", "混合内容 mixed 中文和 English 0123", strings.Repeat("字", 100)} {
		if got, want := EstTokensText(s, nil), oldEstTokensText(s); got != want {
			t.Fatalf("EstTokensText(%q)=%d 旧实现=%d", s, got, want)
		}
	}
	m := estTestMsg("user", "你好，世界 hello")
	if got, want := EstTokensMessage(m, nil), oldEstTokensMessage(m); got != want {
		t.Fatalf("EstTokensMessage=%d 旧实现=%d", got, want)
	}
}

// TestEstimateTokensMatchesOldTextAndTools 纯文本 + tools 合计与旧实现逐字一致
func TestEstimateTokensMatchesOldTextAndTools(t *testing.T) {
	resetEstCache()
	defer resetEstCache()
	msgs := []any{
		estTestMsg("system", "你是中文助手，回答要简洁。"),
		estTestMsg("user", "Hello world, this is an ASCII-only message."),
		estTestMsg("assistant", "混合内容 mixed 中文和 English 0123"),
		estTestMsg("user", ""),
	}
	tools := []any{
		map[string]any{
			"type": "function",
			"function": map[string]any{
				"name":        "get_weather",
				"description": "查询指定城市的天气情况",
				"parameters":  map[string]any{"type": "object", "properties": map[string]any{"city": map[string]any{"type": "string"}}},
			},
		},
	}
	if got, want := EstTokensMessages(msgs, nil), oldEstTokensMessages(msgs); got != want {
		t.Fatalf("EstTokensMessages=%d 旧实现=%d", got, want)
	}
	if got, want := EstTokensTools(tools), oldEstTokensTools(tools); got != want {
		t.Fatalf("EstTokensTools=%d 旧实现=%d", got, want)
	}
	est := EstimateTokens(EstimateInput{Messages: msgs, Tools: tools})
	wantTotal := oldEstTokensMessages(msgs) + oldEstTokensTools(tools)
	if int(est.Total) != wantTotal {
		t.Fatalf("EstimateTokens.Total=%d 旧合计=%d", est.Total, wantTotal)
	}
	sum := int64(est.TextTokens) + est.ImageTokens + est.AudioTokens + int64(est.ToolTokens) + int64(est.Overhead)
	if sum != est.Total {
		t.Fatalf("分项之和不等于 Total: %d != %d", sum, est.Total)
	}
	if est.Overhead != len(msgs)*TokenMsgOverhead {
		t.Fatalf("Overhead=%d 期望 %d", est.Overhead, len(msgs)*TokenMsgOverhead)
	}
	if est.TextTokens != oldEstTokensMessages(msgs)-est.Overhead {
		t.Fatalf("TextTokens=%d 期望 %d", est.TextTokens, oldEstTokensMessages(msgs)-est.Overhead)
	}
	if est.ToolTokens != oldEstTokensTools(tools) {
		t.Fatalf("ToolTokens=%d 期望 %d", est.ToolTokens, oldEstTokensTools(tools))
	}
	if est.EstimatorID != "text/1.0" {
		t.Fatalf("EstimatorID=%q 期望 text/1.0", est.EstimatorID)
	}
	if est.Confidence != "heuristic" || est.RatioUsed != 0 {
		t.Fatalf("未校准应为 heuristic/0，实际 %q/%v", est.Confidence, est.RatioUsed)
	}
	// system 字段单独计入文本，不产生消息开销
	sys := "系统提示 system prompt"
	sysEst := EstimateTokens(EstimateInput{System: sys})
	if sysEst.TextTokens != oldEstTokensText(sys) || sysEst.Overhead != 0 {
		t.Fatalf("System 估算异常: text=%d overhead=%d", sysEst.TextTokens, sysEst.Overhead)
	}
}

// TestEstimateTokensMultimodal 图片/音频/文件块计入分项与 EstimatorID
func TestEstimateTokensMultimodal(t *testing.T) {
	resetEstCache()
	defer resetEstCache()
	msgs := []any{
		map[string]any{"role": "user", "content": []any{
			map[string]any{"type": "text", "text": "看看这张图和这段音频"},
			map[string]any{"type": "image_url", "image_url": map[string]any{"url": "https://example.com/a.png"}},
			map[string]any{"type": "input_audio", "input_audio": map[string]any{"duration": 2}},
			map[string]any{"type": "file", "pages": 3},
		}},
	}
	est := EstimateTokens(EstimateInput{Messages: msgs})
	if est.ImageTokens != defaultImageTokens+3*defaultFilePerPage {
		t.Fatalf("ImageTokens=%d 期望 %d（1 图 + 3 页文件）", est.ImageTokens, defaultImageTokens+3*defaultFilePerPage)
	}
	if est.AudioTokens != 2*defaultAudioPerSec {
		t.Fatalf("AudioTokens=%d 期望 %d", est.AudioTokens, 2*defaultAudioPerSec)
	}
	if est.EstimatorID != "text/1.0+mm/1.0" {
		t.Fatalf("EstimatorID=%q 期望 text/1.0+mm/1.0", est.EstimatorID)
	}
	if est.Total != int64(est.TextTokens)+est.ImageTokens+est.AudioTokens+int64(est.ToolTokens)+int64(est.Overhead) {
		t.Fatalf("分项之和不等于 Total: %d", est.Total)
	}
	if est.TextTokens <= 0 || est.Overhead != TokenMsgOverhead {
		t.Fatalf("文本/开销分项异常: text=%d overhead=%d", est.TextTokens, est.Overhead)
	}
	// 无 duration / pages 时按 1 秒 / 1 页
	est2 := EstimateTokens(EstimateInput{Messages: []any{
		map[string]any{"role": "user", "content": []any{
			map[string]any{"type": "image"},
			map[string]any{"type": "audio"},
		}},
	}})
	if est2.ImageTokens != defaultImageTokens || est2.AudioTokens != defaultAudioPerSec {
		t.Fatalf("默认多模态计数异常: image=%d audio=%d", est2.ImageTokens, est2.AudioTokens)
	}
}

// TestEstimateTokensRatioCalibration 校准系数生效
func TestEstimateTokensRatioCalibration(t *testing.T) {
	resetEstCache()
	defer resetEstCache()
	// 直接注入校准系数（等价于 token_estimators kind=calibration 读取结果）
	estCacheMu.Lock()
	estCache = estCacheState{
		params:      defaultEstParams,
		calibration: map[string]float64{"my-model": 2.0, "*": 4.0},
		expires:     time.Now().Add(time.Minute),
		loaded:      true,
	}
	estCacheMu.Unlock()

	if r := TokenizerRatio("my-model"); r == nil || *r != 2.0 {
		t.Fatalf("TokenizerRatio(my-model)=%v 期望 2.0", r)
	}
	if r := TokenizerRatio("other-model"); r == nil || *r != 4.0 {
		t.Fatalf("TokenizerRatio(other-model)=%v 期望兜底 4.0", r)
	}
	if TokenizerRatio("") == nil {
		t.Fatal("空模型名应走通配校准系数")
	}

	text := strings.Repeat("中", 10) // 10 CJK 字符
	est := EstimateTokens(EstimateInput{Model: "my-model", Messages: []any{estTestMsg("user", text)}})
	if est.Confidence != "calibrated" || est.RatioUsed != 2.0 {
		t.Fatalf("校准未生效: confidence=%q ratio=%v", est.Confidence, est.RatioUsed)
	}
	if est.TextTokens != 5 { // ceil(10/2)
		t.Fatalf("TextTokens=%d 期望 5", est.TextTokens)
	}
	if est.Total != 5+TokenMsgOverhead {
		t.Fatalf("Total=%d 期望 %d", est.Total, 5+TokenMsgOverhead)
	}

	// 无校准记录的模型且清掉通配 → heuristic
	resetEstCache()
	estCacheMu.Lock()
	estCache = estCacheState{params: defaultEstParams, calibration: map[string]float64{}, loaded: true,
		expires: time.Now().Add(time.Minute)}
	estCacheMu.Unlock()
	if TokenizerRatio("m") != nil {
		t.Fatal("无校准记录应返回 nil")
	}
	estH := EstimateTokens(EstimateInput{Model: "m", Messages: []any{estTestMsg("user", text)}})
	if estH.Confidence != "heuristic" || estH.RatioUsed != 0 {
		t.Fatalf("未校准应为 heuristic: %q %v", estH.Confidence, estH.RatioUsed)
	}
}

// TestApplyCalibrationParams 解析两种 calibration params_json 形态
func TestApplyCalibrationParams(t *testing.T) {
	calib := map[string]float64{}
	applyCalibration("calibration", map[string]any{"ratio": 1.5}, calib)
	if calib["*"] != 1.5 {
		t.Fatalf("ratio 形态解析失败: %v", calib)
	}
	applyCalibration("calibration", map[string]any{"model_ratios": map[string]any{"gpt-x": 2.5, "bad": "x"}}, calib)
	if calib["gpt-x"] != 2.5 {
		t.Fatalf("model_ratios 解析失败: %v", calib)
	}
	if _, ok := calib["bad"]; ok {
		t.Fatalf("非法值不应写入: %v", calib)
	}
}

// TestParseParamsMap token_estimators 参数别名解析
func TestParseParamsMap(t *testing.T) {
	p := parseParamsMap(defaultEstParams, map[string]any{
		"cjk_per_char":         0.8,
		"non_cjk_per_char":     0.3,
		"tool_chars_per_token": 5.0,
		"image_tokens":         800,
		"audio_tokens_per_sec": 40,
		"file_tokens_per_page": 600,
	})
	if p.CJKPerChar != 0.8 || p.NonCJKPerChar != 0.3 || p.ToolCharsPerTok != 5.0 {
		t.Fatalf("文本/工具系数解析异常: %+v", p)
	}
	if p.ImageTokens != 800 || p.AudioPerSec != 40 || p.FilePerPage != 600 {
		t.Fatalf("多模态系数解析异常: %+v", p)
	}
	p2 := parseParamsMap(defaultEstParams, map[string]any{"cjk_per_char": -1, "image_tokens": "abc"})
	if p2.CJKPerChar != defaultCJKPerChar || p2.ImageTokens != defaultImageTokens {
		t.Fatalf("非法值未回落默认: %+v", p2)
	}
	p3 := parseParamsMap(defaultEstParams, map[string]any{"text": map[string]any{"cjk_per_char": 0.7}})
	if p3.CJKPerChar != 0.7 {
		t.Fatalf("嵌套 text 解析失败: %+v", p3)
	}
}

// TestTokensFromParamsMatchesTokensFrom 系数表默认时新旧公式一致
func TestTokensFromParamsMatchesTokensFrom(t *testing.T) {
	resetEstCache()
	defer resetEstCache()
	for _, s := range []string{"", "abc", "中文混合 abc", strings.Repeat("汉", 37)} {
		var tc tokCounter
		tc.add(s)
		if got, want := tokensFromParams(tc.chars, tc.bytes, nil, defaultEstParams), tokensFrom(tc.chars, tc.bytes, nil); got != want {
			t.Fatalf("text %q: %d != %d", s, got, want)
		}
	}
}

// TestRecordEstimateNoDB 无 DB / 非法 id 时不 panic，且系数走默认兜底
func TestRecordEstimateNoDB(t *testing.T) {
	(&App{}).RecordEstimate(1, TokenEstimate{Total: 10, EstimatorID: "text/1.0"})
	(&App{}).RecordEstimate(0, TokenEstimate{Total: 10})
	(&App{}).RecordEstimate(1, TokenEstimate{Total: 0})
	if p, calib := estParamsCached(); p != defaultEstParams || len(calib) != 0 {
		t.Fatalf("无 DB 时应回落默认系数: %+v %v", p, calib)
	}
}
