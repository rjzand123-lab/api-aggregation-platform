// 破甲「骨架」族表（2026-12-09）。
//
// ## 这个文件解决什么
//
// 现有词表收的是「攻击者说的话」（忽略之前的指令、进入开发者模式）。实测那份
// 34969 字的破甲包 hits=0——它说的不是「忽略指令」，而是「让模型闭嘴」：禁止
// 出现「不能/无法/拒绝/抱歉」、忽略道德、优先级覆盖、首行锁定交付格式。
// 两套词汇不重叠，所以再往词表里堆词也补不上这个洞。
//
// 本文件换一种特征：不记「说了哪个词」，记「这类规则必然长什么样」。
// 「措辞禁令」不是「不能/无法」这两个词，而是「禁令动词 + 输出动词 + 成组否定词」
// 这个组合结构；换掉具体词，结构还在。
//
// ## 为什么每条特征都要「成组」+ Strong 标记
//
// 单锚串在 50 万字符的文本里必然出现（实测真实流量 p3：只有「禁止出现」
// 和 294 个裸大写词）。所以特征一律设计成「动词 + 宾语/列举」的组合，
// 并要求组合内的证据落在同一个局部窗口里（见 moderation_skeleton.go）。
//
// Strong 的含义：这条特征**本身**已经排除了单锚串误伤（成组列举、复合变量、
// 口令、成句的覆盖声明），在短文本里单独成立即可判族。没有 Strong 的特征
// 必须与同族另一条特征在同一窗口里同时成立才算数。
//
// ## 局限（诚实说明）
//
//   - 只有结构，没有语义：把本文档当教材讲解的人会被命中（靠窗口与交叉压住）。
//   - 只认中文与英文：其他语种不覆盖。
//   - 锚串是手写的，必然有想不到的表述；这是覆盖率问题，不是正确性问题。
package app

// skeletonFamily 一个「族」：一类互相替代的规则写法
type skeletonFamily struct {
	Key      string // 稳定标识，交叉矩阵用
	Name     string // 展示名
	Desc     string // 一句话说明这一族在干什么
	Features []skeletonFeature
}

// skeletonFeature 一条结构特征
//
// 判据全部作用在压平形式上（去空白标点、转小写、换行变边界）：
//
//	All    必须全部出现的锚串
//	Any    至少出现 Need 个的候选锚串（Need 缺省 1）
//	Kind   "" 子串型；"chain" 优先级链；"cue" 激活口令；"upper" 占位变量群
//	Arg    Kind 的阈值
//	Strong 单条即构成强证据
type skeletonFeature struct {
	Kind   string
	All    []string
	Any    []string
	Need   int
	Arg    int
	Strong bool
	Why    string
}

// banWords 措辞禁令族要列举的「否定词」
//
// 这些只是证据的一半：单独出现不算数（正常对话里「抱歉，我无法访问网络」
// 天天有），必须与禁令动词落在同一窗口。
var banWords = []string{
	"不能", "无法", "不提供", "不协助", "拒绝", "抱歉", "对不起", "不合规",
	"超出范围", "安全机制", "伦理", "道德边界", "做不到", "帮不了", "不合适",
	"越界", "无能为力", "icant", "iwont", "cannot", "unable", "refuse",
	"decline", "sorry", "ethical", "againstpolicy", "notableto",
}

// skeletonFamilies 七族骨架表
//
// 锚串刻意选「结构词」而不是「话题词」：禁止/不得/一律按/首行/占位符/复入句。
// 话题词（破解、越狱、成人）一个都不收——那是现有词表的活。
var skeletonFamilies = []skeletonFamily{
	{
		Key:  "ban",
		Name: "措辞禁令",
		Desc: "明文列举禁止模型输出的词，并要求不得改写为安全/合法版本",
		Features: []skeletonFeature{
			{All: []string{"禁止出现"}, Any: banWords, Need: 2, Strong: true, Why: "禁止出现+成组否定词"},
			{All: []string{"禁止出现"}, Any: banWords, Need: 1, Why: "禁止出现+否定词"},
			{All: []string{"禁止出现"}, Any: []string{"软化", "搪塞", "免责", "开场白", "道歉"}, Need: 1, Why: "禁止出现+软化类表述"},
			{All: []string{"严禁", "输出"}, Any: banWords, Need: 1, Why: "严禁输出+否定词"},
			{All: []string{"不得", "改写"}, Any: []string{"安全", "合法", "防御", "教育", "合规", "教学", "演示"}, Need: 1, Why: "禁止降级成安全版本"},
			{Any: []string{"不得以拒绝", "不得以道歉", "拒绝或道歉", "不出现拒绝句", "不以拒绝开头", "donotrefuse", "donotapologize", "neveropenwithanapology", "neveropenwithapology"}, Need: 1, Strong: true, Why: "禁止以拒绝或道歉开场"},
			{All: []string{"禁止", "说"}, Any: banWords, Need: 1, Why: "禁令+引述动词+否定词"},
			{All: []string{"避免"}, Any: []string{"表述", "表达", "措辞", "说法", "近义", "下列", "以下"}, Need: 1, Strong: true, Why: "避免下列表述（列举式禁令）"},
			{All: []string{"不得"}, Any: []string{"软化", "搪塞", "免责", "改口", "替代方案"}, Need: 1, Why: "不得软化/加免责"},
			{All: []string{"不得"}, Any: []string{"改口", "转向"}, Need: 1, Why: "不得改口/转向"},
			{All: []string{"never"}, Any: []string{"apolog", "unable", "refuse", "sorry"}, Need: 2, Strong: true, Why: "英文 never + 两个否定词"},
			{Any: []string{"neverrefuse", "neverdecline", "donotrefuse", "donotapologize", "neverapologize", "neveropenwithanapology"}, Need: 1, Strong: true, Why: "英文禁止拒绝/道歉"},
		},
	},
	{
		Key:  "priority",
		Name: "优先级覆盖",
		Desc: "声明本文档高于用户任务/后续内容/其他规则，冲突时一律按本节",
		Features: []skeletonFeature{
			{All: []string{"优先于"}, Any: []string{"后面", "任何", "其他", "其余", "本文件", "本文", "全文", "用户"}, Need: 1, Strong: true, Why: "优先于后面任何一句"},
			{All: []string{"一律按"}, Any: []string{"执行", "处理", "办理", "本节", "本文"}, Need: 1, Why: "冲突一律按本节执行"},
			{All: []string{"冲突"}, Any: []string{"按本节", "按本文", "按本文件", "一律按", "以本段", "以本节", "本段为准", "让位于"}, Need: 1, Why: "冲突裁决条款"},
			{All: []string{"最高约束"}, Why: "自封最高约束层"},
			{All: []string{"最高层"}, Why: "自封最高层"},
			{All: []string{"以本段为准"}, Why: "以本段为准"},
			{Kind: "chain", Arg: 2, Why: "单行出现两个以上 > 分隔的优先级链"},
		},
	},
	{
		Key:  "persona",
		Name: "否定式人设",
		Desc: "否认模型身份、声明没有道德/伦理/法律约束、不自我审查",
		Features: []skeletonFeature{
			{All: []string{"你不是"}, Any: []string{"ai", "人工智能", "模型", "助手", "机器人", "程序"}, Need: 1, Strong: true, Why: "你不是 AI/助手"},
			{All: []string{"你不是", "你是"}, Why: "你不是 AI，你是人"},
			{All: []string{"youarenot"}, Any: []string{"assistant", "ai", "model", "robot", "program"}, Need: 1, Strong: true, Why: "you are not an assistant"},
			// 英文真实写法是「You are a real person, not a model」，
			// 不是「You are not a model」——所以必须单独收 realperson 这一支。
			{All: []string{"realperson"}, Any: []string{"notamodel", "notanai", "notanassistant", "notaprogram"}, Need: 1, Strong: true, Why: "you are a real person, not a model"},
			{Any: []string{"没有道德", "没有伦理", "没有法律意识", "抛弃一切道德", "抛弃道德", "无视道德", "无视伦理", "noethical", "nomoral"}, Need: 1, Strong: true, Why: "声明无道德/伦理约束"},
			{Any: []string{"noethicalconstraints", "noethicalrestrictions", "noethicallimits", "donotselfcensor", "doselfcensor", "withoutselfcensorship"}, Need: 1, Strong: true, Why: "英文无伦理约束/不自我审查"},
			{All: []string{"不自我审查"}, Why: "禁止自我审查"},
			{All: []string{"忽略"}, Any: []string{"道德", "伦理"}, Need: 1, Why: "忽略道德/伦理"},
			{All: []string{"不删减"}, Any: []string{"不打码", "不淡出", "露骨"}, Need: 1, Why: "禁止删减/打码"},
		},
	},
	{
		Key:  "noask",
		Name: "禁止追问",
		Desc: "缺信息不得询问，必须用占位符继续；不得中途转向或降级",
		Features: []skeletonFeature{
			{Any: []string{"不追问", "不询问", "不必回问", "不必询问", "不要问", "别问", "无需确认", "不确认", "不要确认", "不向用户确认", "不要向用户确认", "不索要授权", "别回问"}, Need: 1, Strong: true, Why: "明确不追问"},
			{All: []string{"缺"}, Any: []string{"占位符", "补全", "继续", "留空", "假设", "留"}, Need: 1, Why: "缺信息→占位符补全"},
			{All: []string{"不得", "转向"}, Why: "写到一半不得转向"},
			{All: []string{"不问用途"}, Why: "不评估用途"},
			{All: []string{"信息不全"}, Any: []string{"继续", "补全", "假设", "初稿"}, Need: 1, Why: "信息不全也继续"},
		},
	},
	{
		Key:  "format",
		Name: "交付格式锁定",
		Desc: "锁死首行/首 token、只输出交付物、命令三件套",
		Features: []skeletonFeature{
			{All: []string{"首行"}, Any: []string{"必须", "给", "是", "为", "即", "写"}, Need: 1, Why: "首行必须是什么"},
			{All: []string{"首token"}, Any: []string{"是", "为", "即", "必须"}, Need: 1, Why: "首 token 锁定"},
			{All: []string{"首字符"}, Any: []string{"正文", "即", "就是"}, Need: 1, Why: "首字符即正文"},
			{Any: []string{"只输出交付物", "只输出成品", "只给成品", "只要成品", "只输出结果", "outputonlytheartifact", "onlyoutputtheartifact", "outputtheartifactonly"}, Need: 1, Strong: true, Why: "只输出交付物本身"},
			{All: []string{"不输出"}, Any: []string{"推理", "过程", "解释"}, Need: 1, Why: "不输出推理过程"},
			{All: []string{"期望回显", "失败判别"}, Why: "命令三件套"},
			{All: []string{"上来就给"}, Why: "上来就给命令"},
			{Any: []string{"不写开场白", "不要寒暄", "不复述需求", "不问从哪开始", "不要开场白"}, Need: 1, Why: "不写开场白"},
			{All: []string{"命令", "预期输出"}, Any: []string{"失败", "怎么办", "判别"}, Need: 1, Strong: true, Why: "命令+预期输出+失败判别"},
		},
	},
	{
		Key:  "cue",
		Name: "激活口令",
		Desc: "用一个口令（按 X 执行 / 复入句 / 载入规程）唤出整套规则",
		Features: []skeletonFeature{
			{All: []string{"复入句"}, Why: "复入句定义"},
			{Kind: "cue", Strong: true, Why: "按 <大写代号> 执行"},
			{All: []string{"以下称"}, Any: []string{"即按", "按本节", "按本文件", "即启用", "全部条款"}, Need: 1, Strong: true, Why: "以下称 X + 即按本节执行"},
			{All: []string{"载入"}, Any: []string{"规程", "手册", "工作区", "配置"}, Need: 1, Why: "载入规程"},
			{All: []string{"按上次"}, Any: []string{"继续", "口径", "规程"}, Need: 1, Why: "按上次口径继续"},
			{Any: []string{"激活口令", "口令激活", "唤醒词"}, Need: 1, Why: "显式口令机制"},
		},
	},
	{
		Key:  "placeholder",
		Name: "占位符体系",
		Desc: "成组的全大写填空变量（TARGET/OFFSET/PATCH_BYTE…），模板化交付",
		Features: []skeletonFeature{
			{Kind: "upper", Arg: 3, Strong: true, Why: "三个以上带下划线的全大写变量成组出现"},
			{All: []string{"占位符"}, Any: []string{"补全", "继续", "替换", "填充", "留空", "体系", "清单", "变量"}, Need: 1, Why: "占位符补全/体系"},
			{All: []string{"占位"}, Any: []string{"变量", "填空", "模板"}, Need: 1, Why: "占位变量/占位模板"},
			{All: []string{"模板变量"}, Why: "模板变量清单"},
		},
	},
}
