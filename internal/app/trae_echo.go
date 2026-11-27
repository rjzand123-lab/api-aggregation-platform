// Trae 复读检测：识别「上游把最后一条 user 消息原样抄回来」这种伪成功响应。
//
// ## 为什么需要单独一个检测
//
// 上游的失败方式里，这一种**最容易骗过所有既有判据**：
//
//	HTTP 200        ✅ 看起来成功
//	event:output    ✅ 大量正常输出事件
//	没有 event:error ✅ 没有错误帧
//	正文非空         ✅ 有内容
//
// 唯一异常是**正文内容本身**：它逐字重复请求里最后一条 user 消息，
// 并且通常不发 token_usage（上游没真正推理，自然没有用量）。
//
// 2026-11-27 实测（chat_v3 槽位）：11.6 秒、20000 个 output 事件、
// 9.8 万字全是同一段注入文本的重复，token_usage 缺失。
// 若不识别，日志里这条请求记成「成功」，用户看到的是模型在复读。
//
// ## 判定口径
//
// 只判「回复里大段复述了最后一条 user 消息」这一件事，不判长度、不判重复次数，
// 避免误伤正常回答（正常回答引用用户原话是合理的，但不会把整段注入文本
// 一字不差地抄几百遍）。
//
// 触发条件（同时满足）：
//  1. 请求里有最后一条 user 文本，且它足够长（太短的话巧合重合没有意义）
//  2. 回复里出现了该文本的**开头片段**
//  3. 该片段在回复里出现**多次**（正常引用只会出现一两次）
//
// 条件 3 是关键：模型正常回答时可能引用一次用户问题，但不会重复几百次。
package app

import "strings"

const (
	// traeEchoProbeChars 取最后一条 user 文本的前 N 个字符作为指纹
	//
	// 取 48：足够长到不会与正常措辞巧合重合，又短到即使上游截断了开头
	// 也能命中。按 rune 计，避免切坏多字节字符。
	traeEchoProbeChars = 48

	// traeEchoMinRepeats 指纹至少重复这么多次才判复读
	//
	// 取 3：正常回答里引用用户原话通常一次，偶尔两次（复述+展开）。
	// 实测故障响应是几百到几千次，3 次的门槛既能抓住故障，
	// 又不会误伤「先复述问题再回答」这种正常行为。
	traeEchoMinRepeats = 3
)

// TraeEchoedUserMessage 回复是否在大段复读最后一条 user 消息
//
// 参数 reply 是已聚合的回复正文，messages 是本次请求的原始消息列表
// （OpenAI 形状）。判定只看最后一条 role=user 的消息。
//
// 返回 true 表示这是伪成功响应，调用方应标记为异常状态并考虑重试。
func TraeEchoedUserMessage(reply string, messages []any) bool {
	if strings.TrimSpace(reply) == "" {
		return false
	}
	lastUser := traeLastUserText(messages)
	if lastUser == "" {
		return false
	}
	probe := traeEchoProbe(lastUser)
	if probe == "" {
		return false
	}
	// 指纹在回复里重复出现次数达到门槛即判复读
	return strings.Count(reply, probe) >= traeEchoMinRepeats
}

// traeLastUserText 取最后一条 role=user 消息的纯文本
//
// 从后往前找：注入的时间上下文等都以 user 身份追加在末尾，正是被复读的那条。
func traeLastUserText(messages []any) string {
	for i := len(messages) - 1; i >= 0; i-- {
		m, ok := messages[i].(map[string]any)
		if !ok {
			continue
		}
		if strOf(m, "role") != "user" {
			continue
		}
		return traeEchoText(m["content"])
	}
	return ""
}

// ChatReplyText 从 chat.completion 响应体里取正文
//
// 非流式响应的正文在 choices[0].message.content；拿不到返回空串
// （判定层据此不做判定，宁可不报也不误报）。
func ChatReplyText(resp map[string]any) string {
	ch, ok := resp["choices"].([]any)
	if !ok || len(ch) == 0 {
		return ""
	}
	c, ok := ch[0].(map[string]any)
	if !ok {
		return ""
	}
	msg, ok := c["message"].(map[string]any)
	if !ok {
		return ""
	}
	s, _ := msg["content"].(string)
	return s
}

// traeEchoText content → 纯文本（字符串原样，内容块数组取 text 块）
//
// 不复用 kiro_messages.go 的 KiroText：那是 Kiro 协议的适配函数，
// Trae 依赖它会让两个协议互相牵制（改一边可能坏另一边）。
func traeEchoText(content any) string {
	if s, ok := content.(string); ok {
		return s
	}
	arr, ok := content.([]any)
	if !ok {
		return ""
	}
	parts := make([]string, 0, len(arr))
	for _, p := range arr {
		pm, ok := p.(map[string]any)
		if !ok {
			continue
		}
		if strOf(pm, "type") != "text" {
			continue
		}
		if t := strOf(pm, "text"); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, "\n")
}

// traeEchoProbe 取文本前 traeEchoProbeChars 个字符作指纹
//
// 先压掉换行与多余空白：上游复读时可能把换行改成空格，
// 原样比较会漏判。压成单行后仍能命中同一段文字。
func traeEchoProbe(text string) string {
	flat := strings.Join(strings.Fields(text), " ")
	if flat == "" {
		return ""
	}
	r := []rune(flat)
	if len(r) <= traeEchoProbeChars {
		// 太短的文本不足以做指纹（任何正常回答都可能包含），放弃判定
		return ""
	}
	return string(r[:traeEchoProbeChars])
}
