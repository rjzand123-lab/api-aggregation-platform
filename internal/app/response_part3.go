// 本文件由 response.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

// collectFrameMetrics 从流式帧里累计用量与结束原因
func collectFrameMetrics(frame map[string]any, out *StreamOutcome) {
	if u, ok := frame["usage"]; ok && u != nil {
		out.Usage = ExtractUsageTokens(u)
	}
	if ch, ok := frame["choices"].([]any); ok && len(ch) > 0 {
		if c, ok := ch[0].(map[string]any); ok {
			if fr, ok := c["finish_reason"].(string); ok && fr != "" {
				out.FinishRsn = fr
			}
			if tc, ok := c["delta"].(map[string]any); ok {
				// 只留正文开头（见 StreamOutcome.Head）：复读判定看的是开头
				// 是否与用户消息重合，攒全文毫无必要且有内存风险。
				//
				// 按 rune 截断而非字节：中文一个字符占 3 字节，按字节切
				// 会切出半个字符，后续字符串比较必然对不上（判定直接失效）。
				if txt, ok := tc["content"].(string); ok && txt != "" {
					out.appendHead(txt)
				}
				if calls, ok := tc["tool_calls"].([]any); ok {
					// 按 index 取最大值，不能 `+= len(calls)` 累加。
					//
					// 2026-11-27 修复：OpenAI 流式协议里同一个工具调用的
					// arguments 是**分片下发**的，每个分片都带相同的 index
					// 并在 delta.tool_calls 里各占一项。累加等于把「一个调用
					// 的 N 个参数字符片」数成 N 个工具调用——实测库里出现过
					// tool_calls_count=857 / 6159 这种数字（真实只有 1~2 个
					// 调用），导致「工具调用统计」完全不可信。
					// 正确语义与 scanChatFrames 一致：工具调用个数 = 最大
					// index + 1（index 从 0 开始，缺省按位置）。
					maxIdx := -1
					for k, item := range calls {
						idx := k
						if tcm, ok := item.(map[string]any); ok {
							if _, has := tcm["index"]; has {
								idx = firstInt(tcm, "index")
							}
						}
						if idx > maxIdx {
							maxIdx = idx
						}
					}
					if maxIdx+1 > out.ToolCalls {
						out.ToolCalls = maxIdx + 1
					}
				}
			}
		}
	}
	// Anthropic 形状：message_delta 里带 usage
	if t, _ := frame["type"].(string); t == "message_delta" {
		if u, ok := frame["usage"].(map[string]any); ok {
			out.Usage = ExtractUsageTokens(u)
		}
		if d, ok := frame["delta"].(map[string]any); ok {
			if sr, ok := d["stop_reason"].(string); ok && sr != "" {
				out.FinishRsn = sr
			}
		}
	}
}

// appendHead 把一段正文增量并入 Head，最多保留 echoHeadLimit 个 rune。
//
// 性能（审查 07 中项 18）：旧实现每帧都整体 []rune(out.Head+txt) 转换
// + 拼接 + 转回，300 帧就是几百 KB 无谓分配。这里加两条快路径：
//   - head 已攒满（headDrained）→ 直接返回，后续帧零成本；
//   - 追加后字节数仍 <= echoHeadLimit（字节数 >= rune 数，故 rune 必不超上限）
//     → 直接字节拼接，不做任何 rune 转换；
//   - 只有跨越上限的那一帧才做一次 rune 截断，截断后置 headDrained。
//
// 结果与旧实现逐字符相同（截断点相同）。
func (o *StreamOutcome) appendHead(txt string) {
	if o.headDrained {
		return
	}
	if len(o.Head)+len(txt) <= echoHeadLimit {
		o.Head += txt
		return
	}
	r := []rune(o.Head + txt)
	if len(r) > echoHeadLimit {
		o.Head = string(r[:echoHeadLimit])
		o.headDrained = true
		return
	}
	o.Head = string(r)
}

// firstInt 取第一个存在的整型字段
func firstInt(m map[string]any, keys ...string) int {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			if n, ok := toIntStrict(v); ok {
				return n
			}
		}
	}
	return 0
}

// ---------------------------------------------------------------- responses 协议转换

// ChatToResponses chat completion → Responses API 响应形状
//
// 严格对齐 PHP common/responses-convert.php responses_chat_to_response()：
//   - id 用 resp_ 前缀（不是上游的 chatcmpl id）
//   - output 项带 id（msg_/rsn_ 前缀）与 status
//   - content 项带 annotations 空数组
//   - reasoning_content → 独立的 reasoning 输出项
//   - **没有** output_text 顶层字段（早期实现多加了这个，与 PHP 不一致）
//   - usage 只有三个字段（无 input_tokens_details）
func ChatToResponses(chat map[string]any) map[string]any {
	if chat == nil {
		return map[string]any{}
	}
	// 已经是 Responses 形状（有 object=response）则原样返回
	if obj, _ := chat["object"].(string); obj == "response" {
		return chat
	}

	output := make([]any, 0, 2)
	choices, _ := chat["choices"].([]any)
	if len(choices) > 0 {
		if c, ok := choices[0].(map[string]any); ok {
			msg, _ := c["message"].(map[string]any)
			text := strOf(msg, "content")
			// 思考内容 → reasoning 输出项
			if reasoning := strOf(msg, "reasoning_content"); reasoning != "" {
				output = append(output, map[string]any{
					"id":   "rsn_" + randomHex(16),
					"type": "reasoning",
					"summary": []any{
						map[string]any{"type": "summary_text", "text": reasoning},
					},
				})
			}
			role := strOf(msg, "role")
			if role == "" {
				role = "assistant"
			}
			output = append(output, map[string]any{
				"id":     "msg_" + randomHex(16),
				"type":   "message",
				"role":   role,
				"status": "completed",
				"content": []any{
					map[string]any{
						"type":        "output_text",
						"text":        text,
						"annotations": []any{},
					},
				},
			})
			// 工具调用是 Responses 的一等输出项，非流式同样不能丢：
			// agent 客户端拿不到 function_call 就会认为模型只是说了句话、
			// 然后结束整个循环（流式版本的同一缺陷见 responses_stream_tool.go）。
			output = append(output, chatToolCallItems(msg)...)
		}
	}

	usage := map[string]any{
		"input_tokens":  0,
		"output_tokens": 0,
		"total_tokens":  0,
	}
	if u, ok := chat["usage"].(map[string]any); ok {
		usage = map[string]any{
			"input_tokens":  firstInt(u, "prompt_tokens"),
			"output_tokens": firstInt(u, "completion_tokens"),
			"total_tokens":  firstInt(u, "total_tokens"),
		}
	}

	return map[string]any{
		"id":         "resp_" + randomHex(16),
		"object":     "response",
		"created_at": nowMs() / 1000,
		"status":     "completed",
		"model":      strOf(chat, "model"),
		"output":     output,
		"usage":      usage,
	}
}
