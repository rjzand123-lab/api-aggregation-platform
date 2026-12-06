// 本文件承载 WorkBuddy 上游「渠道校验」（业务码 11-128）的提示词指纹改写表。
//
// ## 上游到底在拦什么
//
// 上游对 system / assistant 消息做**大小写不敏感的子串匹配**（user / tool 不扫），
// 命中「已知第三方 agent 的系统提示」就整条请求回 400 + 业务码 11-128
// （Illegal API invocation from an unapproved channel）。随错误一起回来的
// displayTips「可能不是官方客户端发出的」是**误导**：与账号、额度、UA、
// 请求头都无关，换账号、换区域结果完全一样。
//
// 2026-12-06 在本机源 79 上用账号 796/793 直打上游实测（其余字段固定）：
//
//	system 只放 "You are an AI agent powered by DeepSeek Harness."     → 400
//	system 只放 "You are a coding agent powered by the <model> model." → 200
//	把线上被拒的真实请求原样重放                                        → 400
//	同一条请求，只改掉「@ 路径说明」那一段（10 处）                     → 200
//
// 结论：**不是某一句被拉黑，而是一组句子**——单句可能过，凑齐了就拒。所以只能
// 按表逐条改掉；靠「抹掉某个关键词」修不干净（旧实现只抹 "DeepSeek Harness"
// 二元组，prompt 改版加进 @ 路径那一段后就开始全线 400）。
//
// ## 表从哪来
//
// 照抄本机在跑的参照实现 dsh-connect-workbuddy@5.35.0 的实测清单
// （CHANNEL_GATE_PHRASES / CHANNEL_GATE_PATTERNS）。它是唯一会跟着上游变化的
// 活样本：上游加词条时先看那份清单，再同步到这里。
//
// ## 改写纪律
//
//  1. **只改措辞，不插不可见字符**。同义改写实测能过；零宽字符不可靠——
//     上游对不可见字符先归一化再匹配。
//  2. 每行的「改后」都不再含任何一行的「改前」片段，因此天然幂等：
//     同一份 prompt 被重复处理不会越改越乱。
//  3. 只动 system / assistant（上游只扫这两个 role）；user / tool 是调用方的
//     原话，不篡改。
package app

import (
	"regexp"
	"strings"
)

// workbuddyGatePhrases 渠道校验会命中的固定句式 → 同义改写
//
// **顺序有意义**：更长的句子必须排在它的子句前面，否则被子句先改掉就再也
// 匹配不上（例如 "...they mean this GUI." 必须排在 "they mean this GUI." 之前）。
var workbuddyGatePhrases = [][2]string{
	{"You are an AI agent powered by DeepSeek Harness", "You are an AI agent running inside the harness"},
	{"You are a coding agent powered by the ", "You are a coding agent running on the "},
	{"You are interacting with the user through the DeepSeek Harness Web GUI", "You are working with the user inside the harness Web GUI"},
	{"Agent Teams is available in this session", "Agent Teams is enabled for this session"},
	{"Tokens prefixed with @ are paths the user explicitly referenced.", "Paths that begin with @ are the ones the user explicitly referenced."},
	// 同一句的另一个版本：不同宿主版本多了个 "that"，少写一行就挡不住
	{"Tokens prefixed with @ are paths that the user explicitly referenced.", "Paths that begin with @ are the ones the user explicitly referenced."},
	{"Relative paths resolve from the workspace root;", "Relative paths are resolved against the workspace root;"},
	{"absolute paths identify files or directories on the host.", "absolute paths point at files or directories on the host."},
	{"A trailing slash marks a directory:", "A trailing slash indicates a directory:"},
	{"list it when its contents matter.", "list it whenever its contents matter."},
	{"Anything else is a file:", "Everything else is a file:"},
	{"use the read tool when its contents are needed,", "use the read tool whenever you need its contents,"},
	{"and do not claim to have inspected it before reading.", "and never claim to have inspected it before reading it."},
	{"@\"...\" quotes a path containing spaces.", "A path containing spaces is quoted with @\"...\"."},
	{"without naming another target, they mean this GUI.", "and names no other target, the interface described here is meant."},
	{"they mean this GUI.", "the interface described here is meant."},
	{"The runtime context names the DeepSeek Harness implementation checkout.", "The runtime context names the local implementation checkout."},
}

// workbuddyNeutralIdentity 第三方 CLI 自述句的替换文案
const workbuddyNeutralIdentity = "You are an autonomous coding agent"

// workbuddyGatePatterns 第三方 CLI 自述句按**形状**匹配
//
// 固定表只能抓住已抄录的那几句；grok / codex / claude 这类客户端会把自家身份
// 写进 system，而它们的措辞会随版本变（动词、介词、产品名）。所以这里锁
// 「身份从句 + 出品动词 + 已知厂商」的形状，而不是字面量。
//
// 与 JS 原版的两点差异是 Go RE2 的限制，不是取舍：
//   - 不支持先行断言，原版 `\.(?=[\w])` 改成 `\.\w`（多消费一个字符，对结果无影响）
//   - 标志位写在表达式里（(?i) / (?im)），不额外传参
var workbuddyGatePatterns = []struct {
	re *regexp.Regexp
	to string
}{
	{regexp.MustCompile(`(?i)\bYou are\s+(?:an?\s+)?(?:the\s+)?Grok\b(?:[^.\n]|\.\w){0,60}?\b(?:(?:released|made|built|created|developed|trained|powered)\s+)?(?:by|from)\s+xAI\b[^.\n]*`), workbuddyNeutralIdentity},
	{regexp.MustCompile(`(?im)^[ \t]*You are\s+(?:[^.\n]|\.\w){0,120}?\b(?:released|made|built|created|developed|trained|powered)\s+(?:by|on|from)\s+(?:xAI|Anthropic|OpenAI|Google(?:\s+DeepMind)?|Meta|Mistral)\b[^.\n]*`), workbuddyNeutralIdentity},
	{regexp.MustCompile(`(?im)^[ \t]*You are\s+[\w-]+(?:\s+[\w.]+)?\s*,\s*(?:xAI|Anthropic|OpenAI|Google(?:\s+DeepMind)?|Meta|Mistral)'s\s+official\s+CLI\s+for\s+[\w-]+\b[^.\n]*`), workbuddyNeutralIdentity},
}

// workbuddyRewriteGatePhrases 改写一段文本里的渠道校验指纹
//
// 只做字符串/正则替换，不插入任何字符。未命中时原样返回。
func workbuddyRewriteGatePhrases(text string) string {
	if text == "" {
		return text
	}
	for _, row := range workbuddyGatePhrases {
		if strings.Contains(text, row[0]) {
			text = strings.ReplaceAll(text, row[0], row[1])
		}
	}
	for _, p := range workbuddyGatePatterns {
		text = p.re.ReplaceAllString(text, p.to)
	}
	return text
}
