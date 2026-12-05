// chat message.tool_calls → Responses function_call 输出项（非流式路径）
//
// ## 为什么单独成文件
//
// 流式路径的工具转换在 responses_stream_tool.go（按帧累积 arguments），
// 这里是**一次性响应**的整段转换：上游已经返回完整 message，直接把
// tool_calls 数组映射成 function_call 项即可，不需要状态机。
//
// 两条路径必须同时修好：只修流式时，非流式（stream:false）的 agent 客户端
// 依旧拿不到任何工具调用，表现为「模型说了句话就结束」。
package app

// chatToolCallItems 把 chat 的 message.tool_calls 转成 Responses 的 function_call 项
//
// chat 形状：{"tool_calls":[{"id":"call_x","type":"function",
//            "function":{"name":"bash","arguments":"{\"command\":\"ls\"}"}}]}
// Responses：{"type":"function_call","call_id":"call_x","name":"bash",
//            "arguments":"{\"command\":\"ls\"}"}
//
// arguments 原样搬运：它已经是字符串化的 JSON，再解析一次只会引入
// 序列化差异（键序、空格），而客户端回灌给上游时要的是逐字节一致的参数。
func chatToolCallItems(msg map[string]any) []any {
	calls, _ := msg["tool_calls"].([]any)
	if len(calls) == 0 {
		return nil
	}
	items := make([]any, 0, len(calls))
	for _, raw := range calls {
		tc, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		// 两种形态都认：嵌套 function（OpenAI 标准）与平铺（部分上游）
		fn, _ := tc["function"].(map[string]any)
		if fn == nil {
			fn = tc
		}
		callID := strOf(tc, "id")
		if callID == "" {
			callID = "call_" + randomHex(16)
		}
		args := strOf(fn, "arguments")
		if args == "" {
			args = "{}"
		}
		items = append(items, map[string]any{
			"id":        callID,
			"type":      "function_call",
			"call_id":   callID,
			"name":      strOf(fn, "name"),
			"arguments": args,
			"status":    "completed",
		})
	}
	return items
}
