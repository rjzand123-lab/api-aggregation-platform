// 模块 C：协议与工具调用结构校验（只读，绝不修改请求）
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"encoding/json"
	"fmt"
	"strings"
)

// 规则名（直接作为 request_logs.protocol_findings 的取值）
const (
	RuleSystemLost        = "system_lost"
	RuleRoleReordered     = "role_reordered"
	RuleAssistantEmpty    = "assistant_empty"
	RuleToolCallIDMissing = "tool_call_id_missing"
	RuleToolCallIDDup     = "tool_call_id_dup"
	RuleToolArgsEmpty     = "tool_args_empty"
	RuleToolArgsInvalid   = "tool_args_invalid"
	RuleMediaBlockUnknown = "media_block_unknown"
	RuleToolCallOrphan    = "tool_call_orphan"
)

// protocolKnownBlockTypes 已知的多模态内容块类型
//
// 不在表内的块类型记为 media_block_unknown：网关不认识，未必是错的，
// 但值得记录（能力是否支持由模型能力表判断）。
var protocolKnownBlockTypes = map[string]bool{
	"text": true, "image_url": true, "input_image": true,
	"image": true, "audio": true, "input_audio": true, "file": true,
}

// ProtocolValidate 校验一份（已归一为 chat 形状的）请求体
// 详细决策记录已移入知识库与提交说明。
func (a *App) ProtocolValidate(body, original map[string]any) []string {
	// 两个开关都关：整段校验跳过（零开销）
	if !a.QualityLogEnabled() && a.QualitySwitch("protocol_validate") == "0" {
		return nil
	}
	msgs, ok := body["messages"].([]any)
	if !ok {
		return nil // 结构异常交由上游/既有逻辑处理，本模块不重复判死
	}

	found := map[string]bool{}
	var order []string
	add := func(rule string) {
		if !found[rule] {
			found[rule] = true
			order = append(order, rule)
		}
	}

	// 1) 转换前后对比：system/developer 是否丢失、角色相对顺序是否被打乱
	if original != nil {
		for _, r := range protocolCompareRoles(original, msgs) {
			add(r)
		}
	}
	// 2) 逐条消息结构（tool_calls 结构、arguments、多模态块）
	for _, r := range protocolEachMessageRules(msgs) {
		add(r)
	}
	// 3) tool_call_id 配对（唯一可能被升级为拦截的规则）
	if protocolToolPairingOrphan(msgs) {
		add(RuleToolCallOrphan)
	}

	if len(order) > 0 {
		FormatProtocolFindings(order)
	}
	return order
}

// FormatProtocolFindings 把违规规则名拼成落库串（逗号分隔，截到 191 字符）
func FormatProtocolFindings(rules []string) string {
	return TruncRunes(strings.Join(rules, ","), 191)
}

// ProtocolEnforceReject 按开关决定是否拦截
//
// 返回拒绝文案；空串表示放行。默认只记录，只有显式开启「记录 + 拦截」才拒绝。
// 拦截时给出可操作的文案（指出是哪条 tool 消息对不上），而不是笼统 400。
func (a *App) ProtocolEnforceReject(rules []string, msgs []any) string {
	hasOrphan := false
	for _, r := range rules {
		if r == RuleToolCallOrphan {
			hasOrphan = true
			break
		}
	}
	if !hasOrphan {
		return ""
	}
	if !a.QualityFlag("protocol_validate") {
		return "" // 默认 0：只记录不拦
	}
	detail := protocolToolOrphanDetail(msgs)
	return "工具调用结构非法：" + detail + "。请检查后重发" +
		"（assistant 的 tool_calls.id 必须与后续 tool 消息的 tool_call_id 一一对应）"
}

// ---------------------------------------------------------------- 规则实现

// protocolRoleSeq 角色序列（developer 视同 system 参与对比）
func protocolRoleSeq(msgs []any) []string {
	out := make([]string, 0, len(msgs))
	for _, item := range msgs {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		role := strOf(m, "role")
		if role == "developer" {
			role = "system"
		}
		out = append(out, role)
	}
	return out
}

// protocolCompareRoles 转换前后对比：system/developer 丢失 + 角色相对顺序
func protocolCompareRoles(original map[string]any, after []any) []string {
	var rules []string
	var beforeMsgs []any
	if v, ok := original["messages"].([]any); ok {
		beforeMsgs = v
	}
	before := protocolRoleSeq(beforeMsgs)
	now := protocolRoleSeq(after)

	// system 丢失：转换前有、转换后一条不剩（会直接改变模型行为，属高危项）
	hasSystemBefore := false
	for _, r := range before {
		if r == "system" {
			hasSystemBefore = true
			break
		}
	}
	hasSystemNow := false
	for _, r := range now {
		if r == "system" {
			hasSystemNow = true
			break
		}
	}
	if hasSystemBefore && !hasSystemNow {
		rules = append(rules, RuleSystemLost)
	}

	// 角色相对顺序：过滤出非 system 角色后比较先后关系是否被调换
	seqBefore := filterNonSystem(before)
	seqNow := filterNonSystem(now)
	if len(seqBefore) > 0 && len(seqNow) > 0 && !stringSliceEqual(seqBefore, seqNow) {
		rules = append(rules, RuleRoleReordered)
	}
	return rules
}

func filterNonSystem(seq []string) []string {
	out := make([]string, 0, len(seq))
	for _, r := range seq {
		if r != "system" {
			out = append(out, r)
		}
	}
	return out
}

// ---- 合并自 protocol_validate_part2.go ----

// 本文件由 protocol_validate.go 按职责拆分而来（原文件超 200 行硬上限）。

func stringSliceEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// protocolEachMessageRules 逐条消息结构规则：assistant 结构、tool_calls.id、arguments、多模态块
func protocolEachMessageRules(msgs []any) []string {
	found := map[string]bool{}
	var order []string
	add := func(rule string) {
		if !found[rule] {
			found[rule] = true
			order = append(order, rule)
		}
	}

	seenIDs := map[string]bool{}
	for _, item := range msgs {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		role := strOf(m, "role")
		tc, hasTC := m["tool_calls"].([]any)
		content := m["content"]

		// assistant 结构：带 tool_calls 时 content 可为 null；不带时应有内容
		if role == "assistant" && (!hasTC || len(tc) == 0) && (content == nil || content == "") {
			add(RuleAssistantEmpty)
		}
		if hasTC {
			for _, r := range protocolToolCallsRules(tc, seenIDs) {
				add(r)
			}
		}
		// 多模态内容块：只识别已知块类型，未知块记录
		if parts, ok := content.([]any); ok {
			for _, part := range parts {
				pm, ok := part.(map[string]any)
				if !ok {
					continue
				}
				if !protocolKnownBlockTypes[strOf(pm, "type")] {
					add(RuleMediaBlockUnknown)
				}
			}
		}
	}
	return order
}

// protocolToolCallsRules 单个 assistant 的 tool_calls 规则
//
// id 非空且唯一、arguments 是合法 JSON 且非空。
// seenIDs 跨消息累计（检测全局重复）。
func protocolToolCallsRules(tc []any, seenIDs map[string]bool) []string {
	found := map[string]bool{}
	var order []string
	add := func(rule string) {
		if !found[rule] {
			found[rule] = true
			order = append(order, rule)
		}
	}

	for _, item := range tc {
		call, ok := item.(map[string]any)
		if !ok {
			add(RuleToolCallIDMissing)
			continue
		}
		id := strings.TrimSpace(strOf(call, "id"))
		if id == "" {
			add(RuleToolCallIDMissing)
		} else if seenIDs[id] {
			add(RuleToolCallIDDup)
		} else {
			seenIDs[id] = true
		}

		var args any
		if fn, ok := call["function"].(map[string]any); ok {
			args = fn["arguments"]
		}
		switch v := args.(type) {
		case nil:
			add(RuleToolArgsEmpty)
		case string:
			if v == "" {
				add(RuleToolArgsEmpty)
			} else {
				// arguments 必须是合法 JSON（上游普遍按字符串解析后再校验 schema）
				var decoded any
				if json.Unmarshal([]byte(v), &decoded) != nil {
					add(RuleToolArgsInvalid)
				}
			}
		}
	}
	return order
}

// protocolToolPairingOrphan 检测 tool_call_id 配对断裂
//
// 每条 role=tool 的 tool_call_id 必须出现在此前某条 assistant 的 tool_calls 中。
// 这是唯一可能升级为「拦截」的规则。
func protocolToolPairingOrphan(msgs []any) bool {
	declared := map[string]bool{}
	for _, item := range msgs {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		role := strOf(m, "role")
		if role == "assistant" {
			if tcs, ok := m["tool_calls"].([]any); ok {
				for _, c := range tcs {
					if call, ok := c.(map[string]any); ok {
						if id := strings.TrimSpace(strOf(call, "id")); id != "" {
							declared[id] = true
						}
					}
				}
			}
			continue
		}
		if role != "tool" {
			continue
		}
		tid := strings.TrimSpace(strOf(m, "tool_call_id"))
		if tid == "" || !declared[tid] {
			return true
		}
	}
	return false
}

// ---- 合并自 protocol_validate_part3.go ----

// 本文件由 protocol_validate.go 按职责拆分而来（原文件超 200 行硬上限）。

// protocolToolOrphanDetail 指出第一条对不上的 tool 消息，供拦截文案定位
//
// 不给完整内容，避免回显用户数据。
func protocolToolOrphanDetail(msgs []any) string {
	declared := map[string]bool{}
	for i, item := range msgs {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		role := strOf(m, "role")
		if role == "assistant" {
			if tcs, ok := m["tool_calls"].([]any); ok {
				for _, c := range tcs {
					if call, ok := c.(map[string]any); ok {
						if id := strings.TrimSpace(strOf(call, "id")); id != "" {
							declared[id] = true
						}
					}
				}
			}
			continue
		}
		if role != "tool" {
			continue
		}
		tid := strings.TrimSpace(strOf(m, "tool_call_id"))
		if tid == "" {
			return fmt.Sprintf("第 %d 条 tool 消息缺少 tool_call_id", i+1)
		}
		if !declared[tid] {
			return fmt.Sprintf("第 %d 条 tool 消息的 tool_call_id 在其之前没有对应的 tool_calls", i+1)
		}
	}
	return "工具调用配对不完整"
}
