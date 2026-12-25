// model_capabilities 表的读取辅助（阶段 5 能力中心化）。
//
// 读库原则：缺表/缺列/DB 未接/查询失败一律静默回退旧路径（model_meta.effort_json），
// 不 panic 也不刷错误日志——能力表是增强层，不是可用性的前提。
package app

import (
	"encoding/json"
	"strings"
)

// modelCapRow 能力表里与思考档位相关的一行
type modelCapRow struct {
	SourceID     int
	ModelID      string
	Support      int // 0 不支持 1 支持 2 仅特定协议
	CanDisable   int // -1 未测 0 否 1 是
	Protocol     string
	Efforts      []string
	MaxOutTokens int
	ContextWin   int
}

// modelCapabilitiesAll 读取整张能力表，返回 "sid|model_id" → 行的映射。
//
// 表不存在或缺列时返回 nil（调用方回退旧路径），查询失败同样返回 nil 且不记日志。
func (a *App) modelCapabilitiesAll() map[string]modelCapRow {
	if a == nil || a.DB == nil {
		return nil
	}
	if !a.tableExists("model_capabilities") {
		return nil
	}
	rows, err := a.DB.Query(
		`SELECT source_id, model_id, thinking_support, thinking_can_disable,
		        thinking_protocol, supported_efforts_json, max_output_tokens, context_window
		   FROM model_capabilities`)
	if err != nil || len(rows) == 0 {
		return nil
	}
	out := make(map[string]modelCapRow, len(rows))
	for _, row := range rows {
		key := modelCapKey(intOf(row, "source_id"), strings.TrimSpace(strOf(row, "model_id")))
		if key == "" {
			continue
		}
		cr := modelCapRow{
			SourceID:     intOf(row, "source_id"),
			ModelID:      strings.TrimSpace(strOf(row, "model_id")),
			Support:      intOf(row, "thinking_support"),
			CanDisable:   -1,
			Protocol:     strings.ToLower(strings.TrimSpace(strOf(row, "thinking_protocol"))),
			MaxOutTokens: intOf(row, "max_output_tokens"),
			ContextWin:   intOf(row, "context_window"),
		}
		if _, ok := row["thinking_can_disable"]; ok && row["thinking_can_disable"] != nil {
			cr.CanDisable = intOf(row, "thinking_can_disable")
		}
		cr.Efforts = parseEffortsJSON(strOf(row, "supported_efforts_json"))
		out[key] = cr
	}
	return out
}

// modelCapKey 能力表主键拼接；sid<=0 或模型名为空返回空串
func modelCapKey(sid int, model string) string {
	if sid <= 0 || model == "" {
		return ""
	}
	return Itoa(sid) + "|" + model
}

// parseEffortsJSON 解析 supported_efforts_json 成网关标准档位数组
func parseEffortsJSON(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var arr []any
	if json.Unmarshal([]byte(raw), &arr) != nil {
		return nil
	}
	return canonicalEffortStrings(arr)
}

// canonicalEffortStrings 归一档位原始名数组（去重保序）
func canonicalEffortStrings(arr []any) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(arr))
	for _, n := range arr {
		s, ok := n.(string)
		if !ok {
			continue
		}
		if c, ok := effortCanonical(s); ok && !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	return out
}

// capsFromModelCapsRow 能力表行 → ModelCaps（供思考渲染读取）
func capsFromModelCapsRow(row modelCapRow) ModelCaps {
	caps := ModelCaps{
		Known:            true,
		SupportsThinking: row.Support == 1 || row.Support == 2,
		CanDisable:       row.CanDisable == 1,
		Protocol:         row.Protocol,
		Efforts:          row.Efforts,
		MaxOutputTokens:  row.MaxOutTokens,
		ContextWindow:    row.ContextWin,
	}
	if row.Support == 0 {
		caps.SupportsThinking = false
		if caps.Protocol == "" {
			caps.Protocol = ProtocolNone
		}
	}
	return caps
}
