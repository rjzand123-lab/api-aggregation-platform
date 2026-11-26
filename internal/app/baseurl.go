// 上游 API 地址（base_url）的归一化：自动补全后缀 + 去重（2026-11-27）。
//
// 背景（真实问题）：用户建源时要手填完整请求地址，前端只有一行提示文案，
// 没有任何校验或补全。于是两种高频错误都直接变成运行时 404：
//
//	填 https://api.deepseek.com/v1                  → 打这个地址 → 404
//	填 .../v1/chat/completions/chat/completions     → 路径重复 → 404
//
// 用户看到的只是「上游 404」，完全猜不到是自己少写/多写了一段后缀。
//
// 为什么不能「统一补 /chat/completions」：各协议期望的完整路径不同
// （见 tierPathSuffix），乱补会把本来正常的源改坏。因此本文件按协议
// 分别处理，且**只对明确知道的协议生效**——未知协议原样返回。
package app

import "strings"

// baseURLSuffix 某协议期望的「完整请求路径」后缀
//
// 返回空串表示该协议不参与自动补全（反代协议各有自己的路径拼接逻辑，
// base_url 直接就是完整端点，见 kiro_upstream.go / iflow.go 等）。
//
// 只列 openai / anthropic 两种标准协议：
//
//	openai    → /chat/completions（OpenAI 兼容规范）
//	anthropic → /v1/messages（Anthropic Messages API）
//
// 其余（trae/kiro/workbuddy/qoder/qwen-code/iflow/gemini-cli）返回空串，
// 因为它们的 base_url 语义是「完整端点」而不是「基址 + 固定路径」。
func baseURLSuffix(protocol string) string {
	switch strings.ToLower(strings.TrimSpace(protocol)) {
	case "openai", "":
		return "/chat/completions"
	case "anthropic":
		return "/v1/messages"
	}
	return ""
}

// NormalizeBaseURL 归一化上游地址：补全缺失后缀 + 消除重复后缀
//
// 处理顺序很重要：
//
//  1. 去空白、去末尾斜杠
//  2. **先检测并消除重复后缀**（去重必须在补全之前，否则
//     `.../chat/completions/chat/completions` 补全后会变成三段）
//  3. 再看是否已有正确后缀，没有才补
//
// 为什么重复检测要循环而不是判断一次：用户可能粘贴了三次，
// 虽然少见但成本极低（一个 for 循环），且能一次修好。
//
// 无法识别的协议原样返回（只做去空白与去末尾斜杠）：
// 猜错比不猜更糟——补错路径会让本来能用的源直接挂掉。
func NormalizeBaseURL(raw, protocol string) string {
	u := strings.TrimSpace(raw)
	if u == "" {
		return ""
	}
	// 末尾斜杠统一去掉：后面拼接判断都以「无尾斜杠」为前提
	u = strings.TrimRight(u, "/")

	suffix := baseURLSuffix(protocol)
	if suffix == "" {
		return u
	}

	// ① 消除重复后缀：`.../chat/completions/chat/completions` → `.../chat/completions`
	//
	// 循环剥掉「末尾再次出现完整后缀」的情况。用 HasSuffix(suffix+suffix)
	// 而不是统计次数，是因为只需要处理「连续重复」，中间夹别的内容
	// 不是用户输入错误而是真实路径，不该动。
	for strings.HasSuffix(u, suffix+suffix) {
		u = strings.TrimSuffix(u, suffix)
	}

	// ② 已有正确后缀则不动
	if strings.HasSuffix(u, suffix) {
		return u
	}

	// ③ 补全
	//
	// 特殊情况：anthropic 的 suffix 自带 /v1，若用户已经写了 /v1 结尾，
	// 直接拼会得到 /v1/v1/messages。此时只补 /messages 部分。
	if protocol == "anthropic" {
		if strings.HasSuffix(u, "/v1") {
			return u + "/messages"
		}
	}
	return u + suffix
}
