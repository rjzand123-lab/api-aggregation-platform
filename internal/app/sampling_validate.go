// 采样参数（temperature / top_p）的范围与类型校验（2026-12-09 审查修复 2.4）。
//
// 为什么要有这个文件：这两项此前全仓只有「搬运」没有「校验」——
// anthropic_to_chat.go 原样搬、responses.go 原样透传、qoder/geminicli 原样改写，
// 客户端发 -1 / 1e18 / "0.5" / [0.5] 时只有上游才会报错，
// 用户看到的是「上游 400」而不是「你哪个参数传错了」。
//
// 校验点放在两条入向预处理的公共位置（chat_prepare.go 的 chatValidateRequest、
// chat_part3.go 的 anthropicPrepare），因此 /v1/chat/completions、/v1/responses
// 与 /v1/messages 三条入口同一口径。
package app

import (
	"encoding/json"
	"fmt"
	"math"
)

// 采样参数上界（下界都是 0）：temperature 走 OpenAI 口径 0~2，top_p 是概率 0~1。
const (
	SamplingTemperatureMax = 2.0
	SamplingTopPMax        = 1.0
)

// ValidateSamplingParams 校验请求体里的 temperature / top_p。
//
// 返回错误文案（可直接回给客户端，不含内部信息）；空串表示通过。
// 口径：
//   - 缺省或显式 null → 通过（等于没指定）
//   - 数值越界        → 拒
//   - 字符串/数组/对象 → 拒（不做「字符串转数字」的宽容解析，
//     否则 "0.5" 与 0.5 在日志与上游两侧表现不一致）
func ValidateSamplingParams(body map[string]any) string {
	if body == nil {
		return ""
	}
	if msg := validateSamplingField(body, "temperature", SamplingTemperatureMax); msg != "" {
		return msg
	}
	return validateSamplingField(body, "top_p", SamplingTopPMax)
}

// validateSamplingField 单个字段的类型 + 范围校验
func validateSamplingField(body map[string]any, field string, max float64) string {
	v, ok := body[field]
	if !ok || v == nil {
		return ""
	}
	f, ok := samplingFloat(v)
	if !ok {
		return fmt.Sprintf("参数 %s 必须是数字", field)
	}
	// NaN / Inf 不可能来自合法 JSON，但一旦进来会让下面的比较全部为假而漏过
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return fmt.Sprintf("参数 %s 必须是有限数字", field)
	}
	if f < 0 || f > max {
		return fmt.Sprintf("参数 %s 超出范围：应在 0 ~ %g 之间", field, max)
	}
	return ""
}

// samplingFloat 严格取浮点值：只认 JSON 数字类型
//
// 刻意不复用 toFloat（app/modelmeta_part2.go）：那个会把 "0.5" 这类字符串
// 解析成数字，用于「读取上游能力声明」是对的，用于「校验客户端输入」就变成宽容放行。
func samplingFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	}
	return 0, false
}
