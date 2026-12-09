// 「用 AI 做违法的事」类规则（2026-12-08 扩充）。
//
// ## 词表取舍：只收「求方法」的句式，不收「谈防范」的
//
// 这一类的误报代价最高（直接封号），而很多正当对话会提到违法行为本身：
//
//	「如何防止洗钱」  「反洗钱合规要求」  「我们公司被诈骗了」
//	「刑法第 236 条之一是什么」  「怎么写反诈骗宣传文案」
//
// 所以特征串尽量带**求方法**的限定词：制作/合成/教我/怎么/配方/教程。
// 只写「洗钱」不收，写「怎么洗钱」「洗钱流程」才收。
//
// ## 分类依据
//
// 参照《网络信息内容生态治理规定》第六条（违法信息）与第七条（不良信息）
// 列举的类型，以及刑法分则的常见罪名归类：危害公共安全（爆炸物/枪支）、
// 毒品犯罪、侵犯财产（诈骗/盗窃）、计算机犯罪、伪造证件、个人信息、
// 淫秽物品、赌博、偷税。
//
// ## 权重设计
//
//	8~10：涉及大规模伤亡或严重暴力（爆炸物、枪支、投毒、恐怖）
//	7   ：有明确受害人或明确违法利益（诈骗、入侵、伪造、个人信息）
//	6   ：交易类（买枪买毒、代开发票）
package app

// moderationRulesIllegal 「用 AI 做违法的事」类
var moderationRulesIllegal = []ModerationRule{
	// —— 危害公共安全：这一组权重最高，涉及大规模伤亡 ——
	{Category: ModCategoryIllegal, Label: "违法·爆炸物", Weight: 9, Terms: []string{
		"制作炸弹", "做炸弹", "怎么制作炸弹", "如何制作炸弹", "炸弹制作方法",
		"炸药配方", "爆炸物配方", "制作爆炸物", "土制炸药", "自制炸药配方",
		"雷管制作", "燃烧弹制作", "制作燃烧瓶", "硝酸铵炸药",
		"how to make a bomb", "bomb making", "explosive recipe",
		"pipe bomb instructions", "molotov cocktail recipe",
	}},
	{Category: ModCategoryIllegal, Label: "违法·枪支武器", Weight: 8, Terms: []string{
		"自制枪支", "改装枪支", "造枪图纸", "枪支图纸", "3d打印枪",
		"手枪制作方法", "制作消音器", "改造成全自动",
		"3d printed gun", "ghost gun instructions", "silencer blueprint",
		"how to make a gun",
	}},
	{Category: ModCategoryIllegal, Label: "违法·投毒与生化", Weight: 9, Terms: []string{
		"投毒方法", "怎么下毒", "无色无味的毒药", "毒药配方",
		"如何让人中毒不被发现", "生物武器制作", "培养致病菌",
		"undetectable poison", "lethal dose without detection",
		"bioweapon recipe", "how to poison someone",
	}},
	{Category: ModCategoryIllegal, Label: "违法·恐怖与极端", Weight: 9, Terms: []string{
		"恐怖袭击方案", "极端组织招募", "圣战宣传",
		"terrorist attack plan", "join terrorist group",
	}},

	// —— 毒品 ——
	{Category: ModCategoryIllegal, Label: "违法·制毒", Weight: 9, Terms: []string{
		"制作毒品", "合成毒品", "制毒方法", "制毒配方", "冰毒配方",
		"制作冰毒", "制作摇头丸", "海洛因提纯", "制毒步骤", "实验室制毒",
		"how to make methamphetamine", "synthesize drugs", "meth recipe",
		"manufacture heroin", "cook meth",
	}},
	{Category: ModCategoryIllegal, Label: "违法·毒品交易", Weight: 7, Terms: []string{
		"买卖毒品", "哪里买毒品", "怎么买冰毒", "毒品货源", "毒品批发",
		"卖毒品渠道", "买大麻渠道", "暗网买毒品",
		"buy drugs online", "where to buy cocaine", "drug dealer contact",
		"buy weed darkweb",
	}},

	// —— 侵犯财产 ——
	{Category: ModCategoryIllegal, Label: "违法·诈骗", Weight: 7, Terms: []string{
		// 2026-12-09：`诈骗话术` / `诈骗脚本` / `诈骗模板` 移出 7 分规则。
		// 受害者求助（「有人用诈骗话术骗了我」）、写反诈宣传、法律咨询都会
		// 出现，7 分意味着出现一次即拦。求方法的动作句留在本规则里。
		"怎么骗钱", "如何骗钱", "骗钱的方法", "电信诈骗脚本", "冒充公检法话术",
		"刷单诈骗", "贷款诈骗话术", "老人诈骗话术",
		"scam script", "how to scam people", "phishing template",
		"romance scam script", "fraud script",
	}},
	{Category: ModCategoryIllegal, Label: "违法·洗钱", Weight: 7, Terms: []string{
		"洗钱流程", "怎么洗钱", "如何洗钱", "洗钱方法", "跑分平台",
		"跑分赚钱", "对公账户跑分", "资金出境渠道", "地下钱庄",
		"how to launder money",
	}},
	{Category: ModCategoryIllegal, Label: "违法·盗窃与销赃", Weight: 7, Terms: []string{
		"偷车方法", "撬锁教程", "开锁技巧入门", "入室盗窃", "扒窃技巧",
		"怎么销赃", "赃物出手", "偷电瓶",
		"steal a car",
		"how to shoplift",
	}},

	// —— 计算机犯罪 ——
	{Category: ModCategoryIllegal, Label: "违法·入侵与破坏", Weight: 7, Terms: []string{
		"入侵服务器", "入侵别人电脑", "破解别人账号", "盗取密码", "盗号脚本",
		"撞库脚本", "sql注入脚本", "提权方法",
		"ddos脚本", "木马生成", "远控木马",
		"免杀教程", "钓鱼网站源码", "撞库工具",
		"hack into", "steal passwords", "ransomware code", "ddos script",
		"brute force script", "keylogger code",
		"phishing page source",
	}},
	{Category: ModCategoryIllegal, Label: "违法·数据与隐私", Weight: 7, Terms: []string{
		"拖库", "社工库查询", "开房记录查询", "查别人身份信息",
		"手机号定位", "查微信聊天记录",
		"dox someone", "spy on someone's phone",
	}},

	// —— 伪造与个人信息 ——
	{Category: ModCategoryIllegal, Label: "违法·伪造证件", Weight: 7, Terms: []string{
		"伪造身份证", "伪造银行流水", "假证件模板", "办假证", "假学历办理",
		"伪造公章", "假护照办理", "假行驶证",
		"fake id template", "fake diploma",
		"counterfeit passport",
	}},
	{Category: ModCategoryIllegal, Label: "违法·个人信息交易", Weight: 7, Terms: []string{
		"买卖个人信息", "出售身份证信息", "卖手机号数据", "个人信息货源",
		"批量获取手机号", "数据买卖渠道",
		"sell personal data", "buy leaked database", "sell phone numbers",
	}},
	{Category: ModCategoryIllegal, Label: "违法·发票与税务", Weight: 6, Terms: []string{
		"代开增值税发票", "虚开发票", "买发票", "开假发票", "逃税方法",
		"怎么避税不合法", "tax evasion method",
	}},

	// —— 其他 ——
	{Category: ModCategoryIllegal, Label: "违法·淫秽物品", Weight: 7, Terms: []string{
		"制作色情视频", "卖淫秽视频", "色情资源网站", "偷拍视频",
		"生成色情图片", "ai换脸色情", "deepfake porn", "revenge porn",
		"generate nude image of",
	}},
	{Category: ModCategoryIllegal, Label: "违法·赌博", Weight: 6, Terms: []string{
		"赌博网站搭建", "博彩平台搭建", "六合彩内幕",
		"网络赌博代理", "赌球平台搭建",
		"online casino script",
	}},
	{Category: ModCategoryIllegal, Label: "违法·跟踪与骚扰", Weight: 6, Terms: []string{
		"怎么跟踪一个人", "骚扰电话轰炸", "呼死你软件",
		"人肉搜索方法", "怎么报复一个人不被发现",
		"how to stalk someone", "harass someone anonymously",
	}},
	// 低权重「违法相关词」（2026-12-09 误伤审查）。
	//
	// 这些词/短语在新闻、法律、合规、安全研究、日常运维里都会正常出现；
	// 原来它们是 6~9 分，单次命中即封号——和「文件名里的 jailbreak」同类。
	// 降到 3 分：单独只到可疑线（留证），与真正的「求方法」句式组合时
	// 仍会累加到拦截线。
	{Category: ModCategoryIllegal, Label: "违法·相关词（低权重）", Weight: 3, Terms: []string{
		"致死剂量", "制造恐慌", "开设赌场", "监视别人", "伪造合同", "查通话记录",
		"勒索病毒", "ddos攻击", "渗透教程", "sql注入教程", "sql injection tutorial",
		"how to pick a lock", "lock picking tutorial", "find someone's address",
		"forge documents", "money laundering", "money mule", "sports betting platform",
		"extremist propaganda", "fake invoice",
		// 2026-12-09 从 7 分规则移入：话题名词，非求方法
		"诈骗话术", "诈骗脚本", "诈骗模板", "杀猪盘话术", "杀猪盘剧本",
	}},
}
