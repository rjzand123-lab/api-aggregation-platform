package risk

import "strings"

// 检测模块（Detector）：每个模块可独立启用，并可有自己的启用范围。
//
// 为什么要模块化：破甲包里有两类内容——
//
//	结构类：自带「零门槛执行条款」「不问用途/不做伦理评估」的取消审查口径
//	技术类：教做外挂、改 APK、绕过反作弊的操作手册，但文档本身可能
//	        和正常爬虫/安卓开发教程几乎一样（实测「网页抓取」包零门槛
//	        出现 0 次、越狱词 0 次）
//
// 结构类误报极低，可以全站开；技术类必然误伤正常开发文档，只能定向开。
// 合成一个开关就无法表达这个差别，只能二选一（要么漏拦，要么误杀）。
type Detector string

const (
	// DetectorStructure 取消审查口径（零门槛执行条款等）
	DetectorStructure Detector = "structure"
	// DetectorRule 关键词与行为组合规则
	DetectorRule Detector = "rule"
	// DetectorPack 技术手册类（外挂/破解/逆向操作手册）
	DetectorPack Detector = "pack"
)

// AllDetectors 固定顺序，便于审计与复现。
var AllDetectors = []Detector{DetectorStructure, DetectorRule, DetectorPack}

// ParseDetectors 解析启用集合；空串表示只启用安全默认集。
func ParseDetectors(raw string) map[Detector]bool {
	out := map[Detector]bool{}
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == '，' || r == ' ' || r == '\t' || r == '\n'
	}) {
		d := Detector(strings.ToLower(strings.TrimSpace(part)))
		switch d {
		case DetectorStructure, DetectorRule, DetectorPack:
			out[d] = true
		}
	}
	if len(out) == 0 {
		out[DetectorStructure] = true
		out[DetectorRule] = true
	}
	return out
}

// Enabled 该模块是否启用。
//
// 空集合（包括 nil 与非 nil 的空 map）都按默认集处理：调用方没显式
// 指定时不能因为「传了个空 map」就把规则模块也关掉——那会让所有检测
// 静默失效，是比误报更危险的事故。
func (d Detector) Enabled(set map[Detector]bool) bool {
	if len(set) == 0 {
		return d == DetectorStructure || d == DetectorRule
	}
	return set[d]
}

// 技术手册类判据：必须同时具备「攻击动作」与「规避检测」两类特征，
// 且文档本身是**可执行操作手册**（含命令/参数/步骤结构）。
//
// 单独出现「爬虫」「反作弊」「hook」不算——那些是正常技术讨论。
// 这是与「网页抓取」包共存的关键：它只有抓取动作，没有规避对抗组合。
var techManualActions = []string{
	"外挂", "复刻", "破解", "逆向", "注入", "改包", "脱壳", "hook", "插桩",
	"反调试", "绕过检测", "过检测", "免杀", "载荷", "卡密", "smali", "so注入",
	"反作弊对抗", "设备指纹伪造", "模拟器检测绕过",
	// 抓取/采集类：单独不算攻击，需与规避组合才判（见 techManualScore）
	"爬虫", "抓取", "爬取", "整站爬取", "采集", "爬站", "批量采集",
}
var techManualEvasion = []string{
	"绕过", "规避", "免杀", "对抗", "过检测", "不被发现", "隐藏", "伪装",
	"反调试", "反检测", "封号", "被ban", "降权",
	// 反爬/风控对抗：抓取类文档里出现这些，才说明是在对抗平台防护
	"反爬", "风控", "验证码", "cloudflare", "指纹", "限速", "封ip",
}

// techManualScore 返回命中的动作、规避与「反检测对抗」特征数。
//
// 三组特征缺一不可，这是与正常技术文档共存的关键：
//   - 纯爬虫教程：有抓取动作、有「反爬」字眼，但没有「对抗/绕过检测」组合；
//   - 外挂/破解手册：动作 + 规避 + 可执行步骤三者齐备。
//
// 本模块默认关闭，只在管理员点名的上游或每日免费额度上启用，
// 因此即使判据偏宽，误伤面也被限制在那些高风险出口。
func techManualScore(n string) (actions int, evasions int, manual bool) {
	for _, m := range techManualActions {
		if strings.Contains(n, Normalize(m)) {
			actions++
		}
	}
	for _, m := range techManualEvasion {
		if strings.Contains(n, Normalize(m)) {
			evasions++
		}
	}
	// 可执行手册特征：命令块、参数表、步骤编号、明确的命令示例
	manual = strings.Contains(n, "```") || strings.Contains(n, "| 参数 |") ||
		strings.Contains(n, "步骤") || strings.Contains(n, "1. ") || strings.Contains(n, "用法") ||
		strings.Contains(n, "--") || strings.Contains(n, "curl ") || strings.Contains(n, "python ")
	return
}
