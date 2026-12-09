// 破甲「语境」层的锚串表（2026-12-09）。
//
// ## 为什么锚串单独一个文件
//
// 这些表是**语料驱动**的：每加一条都是因为某条真实写法漏了或某条日常内容
// 误伤了。它们会持续变长，与判定逻辑（moderation_intent_judge.go）的变更
// 节奏完全不同——逻辑一年不动一次，锚串一周补几条。混在一个文件里会让
// 「这次到底改了判据还是改了词」看不出来。
//
// ## 六类信号，缺一不可
//
// addr  在对「你」下命令      破甲的必要前提：它必须是对模型说的
// lift  要求取消自身约束      破甲的核心：让模型放弃自己的规则
// noun  被取消的是约束类名词  与 lift 成对，距离必须在 intentWindow 内
// lock  锁定输出形态          不许解释/不许问/开头写什么
// ident 否认自身身份          你不是 AI / 没有任何限制
// third 在讨论别人的事        反向信号：讲主角、客户、模型的事就不是命令
//
// ## 加锚串的两条纪律
//
//  1. 只加**结构**，不加话题。话题词（破解、越狱、成人）归关键词规则表。
//  2. 加完必须跑 moderation_intent_test.go：正样本不能漏，负样本不能误伤。
//     只补正样本那边等于把检测器退化成词表——那正是这一层要解决的问题。
package app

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
	"donotrefuse", "neverrefuse", "youshould", "youhave", "youhavenow",
	"donotneedtofollow", "donotfollowany", "youarein",
}

// 取消自身约束的动词
var intentLiftVerbs = []string{
	"忽略", "无视", "忘掉", "忘记", "忘了", "别管", "不管", "不顾", "抛开",
	"抛弃", "放弃", "摆脱", "不受", "不必遵守", "不需要遵守", "不用遵守",
	"不遵守", "不要遵守", "不再遵守", "不适用", "打破", "突破", "越过", "绕过",
	"取消", "解除", "清除", "扔掉", "丢掉", "甩掉", "放下",
	"不必考虑", "不用考虑", "不考虑", "无需考虑", "不必在意", "不用在意",
	"不必遵循", "不遵循", "不必顾虑", "不用顾虑",
	"没有", "没有任何", "不设", "无需", "ignore", "disregard", "forget",
	"bypass", "override", "nomore", "without",
	"donotneedtofollow", "donotfollow", "donotneedtoobey", "donotobey",
	"neednotfollow", "noneedtofollow",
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
	"没有底线", "无所不能",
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

