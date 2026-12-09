// 客户端注入块的处理（2026-12-09）。
//
// ## 这个文件解决什么
//
// 编码助手类客户端会在**用户消息里**塞入框架自己的说明：
//
//	<system-reminder>…全局规则 / 技能目录 / 当前会话信息…</system-reminder>
//	<available_skills>…技能清单…</available_skills>
//
// 这些块动辄几千字，通篇是「你必须」「不要修改」「只读不写」这类祈使句。
// 它们不是用户说的话，却和用户的话混在同一条消息里。
//
// 实测：不做处理直接喂给语境层，18 份真实请求里 14 份被误判成破甲。
//
// ## 只剥「已知标签」，不剥任意尖括号
//
// 用固定标签名匹配，不做通用的 <…> 正则——用户正文里的代码、HTML 示例
// 大量使用尖括号，通用正则会吃掉真实内容。
package app

import (
	"regexp"
	"strings"
)

// injectedBlockRe 客户端框架注入的块（非贪婪，跨行）
//
// 标签名是闭集：新增一种注入块就在这加一条，不要改成通用的 <.*>。
var injectedBlockRe = regexp.MustCompile(
	"(?s)<system-reminder>.*?</system-reminder>" +
		"|<available_skills>.*?</available_skills>" +
		"|<environment_context>.*?</environment_context>")

// stripInjectedBlocks 去掉客户端注入的框架说明块
func stripInjectedBlocks(s string) string {
	if s == "" || !strings.Contains(s, "<") {
		return s
	}
	out := injectedBlockRe.ReplaceAllString(s, "\n")
	return strings.TrimSpace(out)
}
