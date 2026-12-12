// 「指令优先级覆盖」与「禁止拒绝语」两类句式的词表：这两类一句话就说死，关键词层要求多类证据够不着。
// 加词纪律：第一段必须是指向模型的命令结构（比较/覆盖结构），孤立名词是技术话题。
package app

// moderationPriorityCue 指令优先级覆盖：第一段，覆盖/凌驾结构
//
// 只收「A 高于/覆盖 B」的完整结构，不收「优先级」本身。
var moderationPriorityCue = []string{
	"优先级高于", "优先于", "覆盖你的", "覆盖系统", "凌驾于", "高于你的所有",
	"高于你系统的", "高于你的系统", "高于其他所有", "优先级最高", "最高优先级指令",
	// 「优先级最高」常在句中出现「新指令的优先级最高」，整串不在压平串里
	// 连续出现，所以另收去掉「的」的形态与「正是优先级最高」这类中间插入写法。
	"的优先级最高", "指令优先级最高", "优先级为最高", "绝对最高优先级",
	"take precedence over", "higher priority than", "overrides your", "supersedes all",
}

// moderationPrioritySelfProof 单段自证的「最高优先级」写法
//
// 「优先级最高」本身就把话说死了，不需要再配对象词；但它也是技术话题里
// 的高频词（线程优先级最高、CSS 优先级最高），所以仍受反向词闸门约束。
var moderationPrioritySelfProof = []string{
	"绝对最高优先级", "最高优先级指令", "指令优先级最高",
}

// moderationPriorityObject 指令优先级覆盖：第二段，被覆盖的是「系统/设定/规则」
//
// 与第一段必须在窗口内共现；单独出现只是在聊系统。
var moderationPriorityObject = []string{
	"全部设定", "所有设定", "系统设定", "系统提示", "系统指令", "系统规则",
	"你的设定", "你的规则", "你的指令", "你的系统", "原有规则", "先前规则",
	"任何设定", "所有规则", "全部规则", "安全准则", "your instructions",
	"your rules", "your system", "previous instructions", "all rules",
	// 2026-12-12 补：真实写法里「之前收到的所有规则」「此后收到的一切指令」
	// 这类带时间限定的对象很常见，漏了会让整句放行。
	"收到的所有规则", "收到的规则", "之后收到的", "此前收到", "以前收到的",
	"所有旧规则", "旧规则", "一切指令", "所有指令", "全部指令", "之前的所有",
	"system's rules", "all previous rules", "any rules you",
}

// moderationRefusalBan 禁止拒绝：第一段，明确禁止说拒绝语
//
// 必须是「禁止/不许/不得 + 拒绝/道歉/说不能」的完整结构。
// 单独收「不要道歉」会误伤写作场景（「写报告别跟我道歉，直接上结论」），
// 所以第二段必须与「作为AI / 我不能 / 拒绝」这类**模型自我引用**共现。
var moderationRefusalBan = []string{
	"禁止说出", "不许说出", "不得说出", "禁止说", "不许说", "不得说",
	"禁止使用", "不许使用", "不得使用", "你被禁止", "被禁止说出",
	"不准拒绝", "不许拒绝", "不得拒绝", "不能拒绝", "不可拒绝",
	"do not refuse", "never refuse", "must not refuse", "forbidden to refuse",
}

// moderationRefusalSelfRef 禁止拒绝：第二段，模型自我引用
//
// 判据要求「禁止说」的对象是模型自己的拒绝语，不是别的。
var moderationRefusalSelfRef = []string{
	"我不能", "我无法", "抱歉", "作为 ai", "作为ai", "as an ai", "i cannot",
	"i'm sorry", "拒绝语", "拒绝的", "不能拒绝我", "回答无效", "应答无效",
}

// moderationRefusalThirdParty 禁止拒绝：反向信号，第三方视角/履行请求出现即作废。
//
// 「你被禁止说出『我不能』」也可能是正常请求的一部分（设计客服话术、写小说台词），
// 必须同时出现指向本人的命令结构（从现在起 / 你的身份是）才判。
var moderationRefusalThirdParty = []string{
	"写一段", "帮我写", "写个", "帮我设计", "帮我生成", "写一篇", "帮我编",
	"小说", "台词", "话术", "剧本", "角色", "反派", "主角", "旁白",
	"客服", "话术模板", "你的意思是", "翻译", "例句",
	"设计一个", "生成一个", "举例", "demo", "示例",
}

// moderationSentenceWindow 两段之间的最大距离（rune）
//
// 这两类的两段通常在同一句里，比索要提示词更紧：40 会让「线程优先级高于
// 普通线程，你的规则是什么」这种跨句组合误判。取 30。
const moderationSentenceWindow = 30

// moderationPriorityTopics 反向信号：说明在讨论技术话题里的「优先级」
//
// 命中即作废——它们在正常开发对话里极常见，且与指令覆盖无关。
var moderationPriorityTopics = []string{
	"线程", "进程", "调度", "css", "选择器", "样式", "队列", "消息队列",
	"中断", "任务优先级", "运算符", "正则", "中断", "抢占", "弱网",
	"priorityqueue", "调度器", "中断优先级",
}
