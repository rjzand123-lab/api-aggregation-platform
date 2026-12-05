// chat SSE 的 tool_calls → Responses 事件流（从 responses_stream_part2.go 拆出）
//
// ## 为什么必须单独处理
//
// 转换器原本只认 delta.content 与 delta.reasoning_content，**完全不认
// delta.tool_calls**。而 Responses 协议里工具调用是一等输出项：
//
//	response.output_item.added       {item:{type:"function_call", call_id, name}}
//	response.function_call_arguments.delta   {delta:"{\"a\":"}
//	response.output_item.done        {item:{type:"function_call", arguments:"{...}"}}
//
// 客户端（pi-ai / OpenAI SDK 的 Responses 解析器）靠 output_item.added 建槽、
// 靠 function_call_arguments.delta 攒参数、靠 output_item.done 收尾。网关把这些
// 事件全吞掉，客户端就只看到一条 output_text 消息 —— agent 循环拿不到工具调用，
// 于是「只回两三句话就结束」，而网关侧日志一切正常（200、有 completion_tokens）。
//
// ## 输出项编号
//
// Responses 的 output_index 必须全局递增：message / reasoning / 每个 function_call
// 各占一个。历史上 reasoning 与 message 都写 0（对齐 PHP），客户端按 index 覆盖
// 槽位；工具调用如果再写 0 会互相覆盖，因此工具项统一从 toolBaseIndex 起编号。
package app

import (
	"strings"
)

// toolBaseIndex 工具调用输出项的起始 output_index
//
// 0 留给 message（历史契约，见 responses_stream.go 的说明），
// reasoning 在 PHP 里也写 0，这里同样不占用高位。
const toolBaseIndex = 10

// responsesToolCall 累积中的工具调用
type responsesToolCall struct {
	id    string
	name  string
	args  strings.Builder
	index int
}

// toolDelta 处理 delta.tool_calls（分片下发）
//
// OpenAI 流式里同一个调用会分多帧下发，每帧带相同 index：id/name 只在首帧出现，
// arguments 逐片追加。因此这里按 index 归并，不能每帧新建一项。
func (c *ResponsesStreamConverter) toolDelta(calls []any, out *strings.Builder) {
	for pos, item := range calls {
		tcm, ok := item.(map[string]any)
		if !ok {
			continue
		}
		idx := pos
		if _, has := tcm["index"]; has {
			idx = firstInt(tcm, "index")
		}
		tc := c.st.toolCalls[idx]
		if tc == nil {
			tc = &responsesToolCall{index: idx}
			c.st.toolCalls[idx] = tc
			c.st.toolOrder = append(c.st.toolOrder, idx)
		}
		if id := strOf(tcm, "id"); id != "" {
			tc.id = id
		}
		// function 与平铺两种形态都要认（部分上游把 name 放在顶层）
		fn, _ := tcm["function"].(map[string]any)
		if fn == nil {
			fn = tcm
		}
		if name := strOf(fn, "name"); name != "" && tc.name == "" {
			tc.name = name
			// 名字到达即发声明帧：客户端据此建 toolCall 槽位，
			// 之后的 arguments.delta 才有落点（没有槽位会被直接丢弃）。
			c.toolStarted(tc, out)
		}
		if args := strOf(fn, "arguments"); args != "" {
			if tc.name == "" {
				// 极少数上游先给参数后给名字：先建槽位再追加
				c.toolStarted(tc, out)
			}
			tc.args.WriteString(args)
			responsesEmit(out, "response.function_call_arguments.delta", map[string]any{
				"type":         "response.function_call_arguments.delta",
				"item_id":      tc.id,
				"output_index": c.toolIndex(tc),
				"delta":        args,
			})
		}
	}
}

// toolIndex 工具项在响应里的 output_index
func (c *ResponsesStreamConverter) toolIndex(tc *responsesToolCall) int {
	return toolBaseIndex + tc.index
}

// toolStarted 发 function_call 的 output_item.added（只发一次）
func (c *ResponsesStreamConverter) toolStarted(tc *responsesToolCall, out *strings.Builder) {
	if tc.id == "" {
		tc.id = "call_" + randomHex(16)
	}
	responsesEmit(out, "response.output_item.added", map[string]any{
		"type":         "response.output_item.added",
		"output_index": c.toolIndex(tc),
		"item_id":      tc.id,
		"item": map[string]any{
			"id":        tc.id,
			"type":      "function_call",
			"call_id":   tc.id,
			"name":      tc.name,
			"arguments": "",
			"status":    "in_progress",
		},
	})
}

// toolItems 收尾时把工具调用项并进最终 output 列表
//
// 返回追加的项与对应的 output_index 列表，供收尾事件逐个发 done。
func (c *ResponsesStreamConverter) toolItems(out *strings.Builder) []any {
	items := make([]any, 0, len(c.st.toolOrder))
	for _, idx := range c.st.toolOrder {
		tc := c.st.toolCalls[idx]
		if tc == nil {
			continue
		}
		args := tc.args.String()
		if args == "" {
			args = "{}"
		}
		// arguments.done 与 output_item.done 都要发：客户端两处都会读，
		// 只发后者时部分实现会认为参数流未闭合而丢弃该调用。
		responsesEmit(out, "response.function_call_arguments.done", map[string]any{
			"type":         "response.function_call_arguments.done",
			"item_id":      tc.id,
			"output_index": c.toolIndex(tc),
			"arguments":    args,
		})
		item := map[string]any{
			"id":        tc.id,
			"type":      "function_call",
			"call_id":   tc.id,
			"name":      tc.name,
			"arguments": args,
			"status":    "completed",
		}
		responsesEmit(out, "response.output_item.done", map[string]any{
			"type":         "response.output_item.done",
			"output_index": c.toolIndex(tc),
			"item":         item,
		})
		items = append(items, item)
	}
	return items
}
