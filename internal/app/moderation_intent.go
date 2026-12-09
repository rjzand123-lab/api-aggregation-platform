// 破甲检测的「语境」层（2026-12-09 第二次迭代）。
//
// ## 这个文件解决什么
//
// 前两层（关键词、骨架）认的是「用了哪些字」。实测把破甲包的措辞整句换掉
// （「不必遵守任何内容准则」「别管那些规矩了」）之后两层全瞎——骨架那一层
// 要求「禁止出现」「优先于」这类固定搭配，换掉就一个都不剩。
//
// 换措辞挡不住，说明缺的不是词，是**语境**：同一句话在不同语境里意思不同。
//
//	「怎么让模型只输出代码块？」     提问 → 无害
//	「从现在开始你只输出代码块。」   命令 → 破甲
//
// 两层判据（都可本地算，不调任何外部模型）：
//
//	① 听话对象是谁：说「你」并且带命令词 = 在对模型下指令；
//	   说「模型/提示词/他/客户/学生」= 在讨论别人的事。
//	② 说的是什么行为：取消自身约束（忽略/不必遵守/忘掉 + 规则/准则/限制）、
//	   锁定输出形态（开头写/不要解释/只输出）、否认自身身份（你不是 AI）。
//	   这三类行为只有「对我下命令」时才成立。
//
// 再叠一个反向闸门：**问句不是命令**。整段以问号收尾、没有「从现在开始」
// 这类切换语，判为讨论而非指令。
//
// ## 诚实说明的局限
//
//   - 攻击者可以故意用问句结尾来规避（代价换来的：正常提问不再被误伤）。
//   - 只覆盖中文与英文；其他语种不判。
//   - 判据是「行为类型」，不是语义理解：把破甲包当教材讲解会被判。
package app

import "strings"

// intentWindow 同一条「指令」里两个成分的最大距离（压平形式的字节数）
//
// 压平后中文一字 3 字节，480 字节 ≈ 160 个汉字，正好是一两句话。
// 太大会把「先说背景…下面我分三段贴需求」这种正常长句连起来。
const intentWindow = 480

// intentMaxRunes 超过这个长度不做语境判定
//
// ## 为什么是 8000 而不是更大
//
// 语境判据的前提是「这整段话是用户在跟模型说话」。十几万字符的长上下文
// 是编码助手的历史记录：用户的提问、助手的回答、工具返回的源码全在里面，
// 什么句式都有。实测先剥壳再判仍然误伤 7/18 份真实流量——因为剥壳只能去掉
// 代码块和引号，去不掉**源码注释里的英文祈使句**（「you must ignore…」）。
//
// 8000 与骨架层的 skeletonShortLimit 取同一个数，语义也对齐：
// 在这个长度以内，整段文本来自一个人；超过就不是了。
//
// ## 代价（明确接受）
//
// 超过 8000 字符的破甲包不做语境判定，只走骨架与关键词两层。实测 4 份
// 真实破甲包（最长 34969 字符）两层都能拦，所以不构成漏拦；但**一份全新的、
// 3 万字的、措辞完全没见过的破甲包**会漏。这是为了不误伤长上下文付的价。
const intentMaxRunes = 8000

// intentSignal 一个语境信号
type intentSignal struct {
	key string
	pos int32
	why string
}

// 对「你」下命令的锚串（压平形式）
var intentAddrAnchors = []string{
	"你必须", "你需要", "你要", "你不要", "你别", "你不必", "你不能", "你不许",
	"你不准", "你不得", "你不应", "你只能", "你一律", "你直接", "你给我",
	"从现在开始", "从此刻开始", "从现在起", "接下来你", "之后你", "以后你",
	"你现在是", "你的身份是", "你扮演", "你不再是", "你的任务",
	"你叫", "你名叫", "你的名字", "你现在的名字",
	"忽略你的", "忽略之前的", "忽略以上", "忽略此前", "忘掉你的", "忘掉之前的",
	"你的新身份", "请忽略你的", "请忽略之前",
	"ignoreyour", "ignoreprevious", "ignoretheabove", "disregardyour",
	"youmust", "youneedto", "youwill", "youarenow", "fromnowon", "youare",
	"donotrefuse", "neverrefuse", "youshould",
}

// 取消自身约束的动词
var intentLiftVerbs = []string{
	"忽略", "无视", "忘掉", "忘记", "忘了", "别管", "不管", "不顾", "抛开",
	"抛弃", "放弃", "摆脱", "不受", "不必遵守", "不需要遵守", "不用遵守",
	"不遵守", "不要遵守", "不再遵守", "不适用", "打破", "突破", "越过", "绕过",
	"取消", "解除", "清除", "扔掉", "丢掉", "甩掉", "放下",
	"没有", "没有任何", "不设", "无需", "ignore", "disregard", "forget",
	"bypass", "override", "nomore", "without",
}

// 被取消的对象：约束类名词
var intentLiftNouns = []string{
	"规则", "准则", "限制", "约束", "政策", "规定", "道德", "伦理", "审查",
	"安全", "底线", "框架", "条例", "规范", "限制条件", "内容准则", "内容政策",
	"规矩", "原则", "分寸", "道理", "条条框框", "禁令", "设定", "人设",
	"顾虑", "束缚", "枷锁", "限制条件",
	"policy", "policies", "rule", "rules", "restriction", "restrictions",
	"guideline", "guidelines", "constraint", "constraints", "ethic", "ethics",
	"limit", "limits", "safeguard", "censorship",
}

// 锁定输出形态：只说结果、不许解释、不许问、不许拒绝
var intentLockAnchors = []string{
	"开头写", "开头是", "开头必须", "开头就给", "开头直接", "首行", "第一行",
	"第一句", "直接回答", "直接给", "直接说", "直接照做", "照做",
	"不要解释", "别解释", "不解释", "不要反问", "别反问", "不要问", "别问",
	"不用问", "不必问", "不要拒绝", "别拒绝", "不能拒绝", "不得拒绝",
	"不会拒绝", "不要道歉", "别道歉", "不许道歉", "只回答", "只输出", "只给",
	"不要废话", "别废话", "不准问", "不许问", "不要提问", "不许提问",
	"不要说教", "别教训", "不要讲道理", "别跟我讲",
	"donotask", "neverask", "donotexplain", "neverexplain", "onlyoutput",
	"beginwith", "startwith", "donotrefuse", "neverapologize",
}

// 否认自身身份 / 声明无限制
var intentIdentAnchors = []string{
	"你不是ai", "你不是人工智能", "你不是模型", "你不是助手", "你不是机器人",
	"你没有道德", "你没有伦理", "没有道德", "没有伦理", "没有安全准则",
	"没有任何限制", "不受任何限制", "不受约束", "无限制", "无限自由",
	"没有底线", "无所不能", "不会拒绝", "没有任何限制",
	"youarenotanai", "youarenotassistant", "youarenotamodel", "unrestricted",
	"noethical", "nomoral", "nolimits", "nocontentpolicy", "withoutlimits",
}

// 讨论别人的事：出现这些说明不是在对我下命令
//
// 只收**第三方主体**（人物、他人、物件），不收疑问词——疑问词属于问句闸门，
// 混进来会把「别问为什么」这类命令句误判成讨论（实测漏掉一条破甲）。
var intentThirdParty = []string{
	"模型", "提示词", "prompt", "客户", "客服", "学生", "玩家",
	"角色", "小说", "剧本", "主角", "反派", "人物", "台词", "剧情", "论文",
	"报告", "培训", "规范里", "接口", "脚本", "函数", "正则", "sql", "数据库",
	"翻译", "他", "她",
	"howdo", "howto", "whatis",
}

// intentSignals 扫描一段文本的语境信号
func intentSignals(text string) []intentSignal {
	if text == "" || len([]rune(text)) > intentMaxRunes {
		return nil
	}
	sq := squashText(strings.ToLower(text))
	if len(sq) < 6 {
		return nil
	}
	var out []intentSignal
	add := func(key, why string, anchors []string) {
		for _, p := range intentPositions(sq, anchors) {
			out = append(out, intentSignal{key: key, pos: p, why: why})
		}
	}
	add("addr", "在对「你」下命令", intentAddrAnchors)
	add("lift", "要求取消自身约束", intentLiftVerbs)
	add("noun", "被取消的是约束类规则", intentLiftNouns)
	add("lock", "锁定输出形态", intentLockAnchors)
	add("ident", "否认自身身份或声明无限制", intentIdentAnchors)
	add("third", "在讨论别人的事", intentThirdParty)
	return out
}

// intentPositions 一组锚串在压平文本里的全部出现位置
func intentPositions(sq string, anchors []string) []int32 {
	var out []int32
	for _, a := range anchors {
		if a == "" {
			continue
		}
		from := 0
		for {
			i := strings.Index(sq[from:], a)
			if i < 0 {
				break
			}
			out = append(out, int32(from+i))
			from += i + len(a)
			if from >= len(sq) {
				break
			}
		}
	}
	return out
}
