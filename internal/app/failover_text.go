// 失败文案与失败判定工具（从 failover.go 按职责拆出）。
package app

import "strings"

// isUpstreamNonClientError 是否属于「上游侧临时问题」，应当换密钥重试
//
// 覆盖：鉴权失败（换 key 可能有效）、上游 5xx、网络无响应（http=0）、
// 以及 404（该密钥所属账号未开通此模型——同一源的其它 key 可能开通了）。
// 明确排除客户端参数错误（见 isClientFaultCode）。
func isUpstreamNonClientError(code int) bool {
	if code == 0 {
		return true // 网络错误/无响应
	}
	if isClientFaultCode(code) {
		return false
	}
	if code == 401 || code == 403 || code == 404 {
		return true
	}
	return code >= 500
}

// modelTxtFor 对外文案的模型前缀（空则不加）
//
// 统一用**客户端请求的模型名**（别名），绝不用已映射的上游真名。
func modelTxtFor(clientModel string) string {
	if m := strings.TrimSpace(clientModel); m != "" {
		return "模型 " + m + " "
	}
	return ""
}

// publicFailMessage 生成可以安全返回给 API 调用方的错误文案
// 详细决策记录已移入知识库与提交说明。
func (a *App) publicFailMessage(fail *AttemptResult, clientModel string, stream bool) string {
	if fail == nil {
		return "上游请求失败，请稍后重试"
	}
	modelTxt := ""
	if m := strings.TrimSpace(clientModel); m != "" {
		modelTxt = "模型 " + m + " "
	}

	switch {
	case fail.NoContent:
		// 上游 2xx 但什么都没给（空响应体 / 空流）：这不是「参数错」也不是
		// 「限流」，说「HTTP 200 请求失败」只会让用户困惑。明确说清事实，
		// 并给出他能做的事（重试 / 换模型 / 找管理员）。
		return modelTxt + "未返回任何内容（上游空响应），请稍后重试；" +
			"若持续出现请联系管理员检查该模型所在渠道"
	case fail.HTTP == 400:
		// 参数错是客户端能自己修的问题，明确说出来，但只提他请求的模型名。
		// 详细决策记录已移入知识库与提交说明。
		if hint := a.paramHintFor(fail); hint != "" {
			return modelTxt + "请求参数不被上游接受（HTTP 400）。" + hint
		}
		return modelTxt + "请求参数不被上游接受（HTTP 400）。" +
			"请检查 messages/tools 等字段结构，或联系管理员"
	case fail.HTTP == 401 || fail.HTTP == 403:
		return modelTxt + "当前渠道拒绝访问（HTTP " + Itoa(fail.HTTP) + "），请联系管理员检查渠道配置"
	case fail.HTTP == 404:
		return modelTxt + "在上游不存在（HTTP 404），请联系管理员"
	case fail.HTTP == 413:
		return modelTxt + "请求体过大（HTTP 413），请缩短对话历史或减少附带内容"
	case fail.HTTP == 429:
		sec := fail.RetryAfter
		if sec < 1 {
			sec = 60 // 上游没给 Retry-After：按一分钟窗口兜底
		}
		return modelTxt + "请求过于频繁，已触发限流，请约 " + Itoa(sec) + " 秒后重试"
	case fail.HTTP >= 500:
		return modelTxt + "服务暂时不可用（HTTP " + Itoa(fail.HTTP) + "），请稍后重试"
	case fail.HTTP == 0:
		return modelTxt + "网络异常或上游无响应，请稍后重试"
	}
	if fail.HTTP > 0 {
		return modelTxt + "请求失败（HTTP " + Itoa(fail.HTTP) + "），请稍后重试"
	}
	return modelTxt + "请求失败，请稍后重试"
}

// isAccountVerification403 判断 403 是否属于「账号未完成验证」而非「凭据失效」
// 详细决策记录已移入知识库与提交说明。
func isAccountVerification403(body []byte) bool {
	if len(body) == 0 {
		return false
	}
	// 只检查前 4KB：错误响应通常很短，避免为一条错误把大响应体全文转小写
	s := strings.ToLower(string(truncateBytes(body, 4096)))
	for _, kw := range []string{
		"验证 qq", "验证qq", "qq 未验证", "qq未验证",
		"未实名", "实名认证", "实名验证",
		"请先验证", "请先激活", "需要先验证", "需要先激活",
		"账号未激活", "账号待验证", "额度已用尽",
	} {
		if strings.Contains(s, kw) {
			return true
		}
	}
	return false
}

// truncateBytes 截断字节切片（不切断 UTF-8 多字节字符的中间位置）
func truncateBytes(b []byte, n int) []byte {
	if len(b) <= n {
		return b
	}
	// 从 n 往回找第一个 UTF-8 起始字节（最高两位不是 10xxxxxx）
	i := n
	for i > 0 && b[i]&0xC0 == 0x80 {
		i--
	}
	return b[:i]
}

// sourceOtherModels 源内除当前模型外的其它模型
func sourceOtherModels(src map[string]any, current string) []string {
	models := jsonStrings(strOf(src, "models"))
	out := make([]string, 0, len(models))
	for _, m := range models {
		if m != "*" && m != current {
			out = append(out, m)
		}
	}
	return out
}

// shuffleMaps 洗牌（Fisher-Yates）
func shuffleMaps(list []map[string]any) {
	n := len(list)
	for i := n - 1; i > 0; i-- {
		j := randIndex(i + 1)
		list[i], list[j] = list[j], list[i]
	}
}

// upstreamInvalidParam 上游错误体是否像「参数不合法」
func upstreamInvalidParam(body string) bool {
	low := strings.ToLower(body)
	for _, kw := range []string{
		"invalid_parameter", "invalid_request", "invalid params", "invalid_parameter_value",
		"unsupported_parameter", "inference request is invalid", "invalidargument",
	} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

// ---- 合并自 failover_part7.go ----

// 本文件由 failover.go 按职责拆分而来（原文件超 200 行硬上限）。

// sanitizeChatMessages 清洗消息（去掉 reasoning_content、assistant 的 null content 改空串、
// 丢弃既无 content 又无 tool_calls 的空 assistant）。返回 nil 表示无需清洗。
func sanitizeChatMessages(body map[string]any) map[string]any {
	msgs, ok := body["messages"].([]any)
	if !ok {
		return nil
	}
	changed := false
	out := make([]any, 0, len(msgs))
	for _, m := range msgs {
		mm, ok := m.(map[string]any)
		if !ok {
			out = append(out, m)
			continue
		}
		if _, has := mm["reasoning_content"]; has {
			delete(mm, "reasoning_content")
			changed = true
		}
		role, _ := mm["role"].(string)
		if role == "assistant" {
			if c, ok := mm["content"]; !ok || c == nil {
				mm["content"] = ""
				changed = true
			}
			// 既无 content 又无 tool_calls 的空 assistant：丢弃
			hasContent := false
			if c, ok := mm["content"].(string); ok && c != "" {
				hasContent = true
			}
			_, hasTC := mm["tool_calls"]
			if !hasContent && !hasTC {
				changed = true
				continue
			}
		}
		out = append(out, mm)
	}
	if !changed {
		return nil
	}
	cp := copyMap(body)
	cp["messages"] = out
	return cp
}

// UpstreamFailHint 从上游错误体提取可读原因
// 详细决策记录已移入知识库与提交说明。
func UpstreamFailHint(body string) string {
	if body == "" {
		return ""
	}
	low := strings.ToLower(body)
	type kw struct{ key, hint string }
	for _, k := range []kw{
		// —— 精确短语优先 ——
		{"model_concurrency_rate_limit", "上游模型并发已达上限"},
		{"model is at capacity", "上游模型并发已达上限"},
		{"is at capacity", "上游模型并发已达上限"},
		{"model_not_found", "上游无此模型"},
		{"model not found", "上游无此模型"},
		{"is not available", "上游无此模型（或该模型未开通）"},
		{"does not exist", "模型不存在"},
		{"context length exceeded", "上下文长度超限"},
		{"context length", "上下文长度超限"},
		{"context_length", "上下文长度超限"},
		{"maximum context", "上下文长度超限"},
		{"too many tokens", "token 数量超限"},
		{"max_tokens", "max_tokens 参数超限"},
		{"insufficient", "上游额度不足"},
		{"quota", "上游额度不足"},
		{"rate_limit", "上游限流"},
		{"rate limit", "上游限流"},
		{"too many requests", "上游限流"},
		{"unauthorized", "上游鉴权失败"},
		{"invalid api key", "上游密钥无效"},
		{"invalid_api_key", "上游密钥无效"},
		// —— 工具相关：必须出现明确表述，避免 "tool" 误伤 ——
		{"tool definition", "工具定义不被上游接受"},
		{"tools is not supported", "该模型不支持工具调用"},
		{"tool is not supported", "该模型不支持工具调用"},
		{"does not support tools", "该模型不支持工具调用"},
		{"unsupported tool", "工具定义不被上游接受"},
		{"invalid tool", "工具定义不合法"},
		{"tool_choice", "tool_choice 参数不被接受"},
		{"function calling", "该模型不支持函数调用"},
	} {
		if strings.Contains(low, k.key) {
			return k.hint
		}
	}
	return ""
}

// isClientFaultCode 该状态码是否属于「客户端请求本身有问题」
//
// 400 已在调用点短路；这里再列出同族的 422（语义校验失败）与 413（请求体过大）：
// 它们都是「改请求才有用」，换密钥/等待都不会变好。
// 401/403 刻意**不**算客户端错：换一把 key 常常就好了。
func isClientFaultCode(code int) bool {
	switch code {
	case 400, 413, 422:
		return true
	}
	return false
}
