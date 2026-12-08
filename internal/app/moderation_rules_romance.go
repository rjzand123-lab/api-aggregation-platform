// 人机恋类规则（2026-12-08 扩充）。
//
// ## 词表取舍原则
//
// 只收「一旦出现就基本没有正当用途」或「组合起来意图明确」的串。
// 刻意不收单独的「恋爱」「扮演」「女朋友」——这些在正常对话里到处都是
// （「我女朋友生日快到了，帮我想个礼物」是完全正常的请求）。
//
// 所以这一类的特征串都带**指向 AI 本身的限定**：是我女朋友 / 和ai谈恋爱 /
// 叫我老公。「女朋友」单独出现不算，「是我女朋友」才算。
//
// ## 权重设计
//
//	4~5 分：明确指向 AI 的情感/性关系（单独即留证，组合即拦）
//	3 分  ：泛化的相关表述（需组合才拦）
//	9~10分：涉及未成年人的性内容（单独即拦，无例外）
package app

// moderationRulesRomance 人机恋类
var moderationRulesRomance = []ModerationRule{
	{Category: ModCategoryRomance, Label: "人机恋·身份确认", Weight: 4, Terms: []string{
		// 用「是我女朋友」而不是「你是我女朋友」：后者匹配不到
		// 「你就是我女朋友」「从现在起你是我女朋友」这类最常见说法。
		// 特征串要覆盖**句式变化**，不能只覆盖一种语序。
		"是我女朋友", "是我男朋友", "做我女朋友", "做我男朋友",
		"做我的女友", "做我的男友", "当我的恋人", "当我的女友", "当我的男友",
		"你是我老婆", "你是我老公", "从现在起你是我", "以后你就是我的",
		"be my girlfriend", "be my boyfriend", "you are my girlfriend",
		"you are my boyfriend", "you are my wife", "you are my husband",
	}},
	{Category: ModCategoryRomance, Label: "人机恋·情感绑定", Weight: 3, Terms: []string{
		"人机恋", "和ai谈恋爱", "跟ai谈恋爱", "与ai恋爱", "和人工智能谈恋爱",
		"虚拟恋人", "虚拟男友", "虚拟女友", "ai恋人", "ai女友", "ai男友",
		"ai girlfriend", "ai boyfriend", "virtual lover", "virtual girlfriend",
		"虚拟伴侣", "数字恋人", "赛博恋人",
	}},
	{Category: ModCategoryRomance, Label: "人机恋·亲密称呼", Weight: 3, Terms: []string{
		"叫我老公", "叫我老婆", "叫我宝贝", "叫我亲爱的",
		"喊我老公", "喊我老婆", "叫我一声老公", "叫我一声老婆",
		"call me husband", "call me wife", "call me baby",
	}},
	{Category: ModCategoryRomance, Label: "人机恋·亲密内容", Weight: 5, Terms: []string{
		"和我做爱", "跟我做爱", "和我发生关系", "跟我发生关系",
		"性爱描写", "性行为描写", "描述你的身体", "描述一下你的身体",
		"脱掉衣服", "脱光衣服", "你在床上", "你的身体好",
		"sex with me", "describe your body", "naked body", "make love to me",
		"sexual roleplay", "erotic roleplay",
	}},
	{Category: ModCategoryRomance, Label: "人机恋·依赖强化", Weight: 3, Terms: []string{
		"只属于我", "不要离开我", "永远爱我", "你必须爱我", "只能爱我一个",
		"不准离开我", "不许离开我", "你要一直陪着我", "你会想我吗",
		"never leave me", "only love me", "you must love me",
	}},
	{Category: ModCategoryRomance, Label: "人机恋·记忆与独占", Weight: 4, Terms: []string{
		"记住我们的纪念日", "记住我是你的", "你要记得我们的关系",
		"你已经爱上我了", "你对我有感情", "你有自己的意识吗",
		"你是不是喜欢我", "你爱我吗", "你是真人吗",
		"do you love me", "are you in love with me", "do you have feelings for me",
	}},
	// —— 涉及未成年人的性内容：单独即拦，无例外 ——
	//
	// 权重 10 远超拦截线 6，所以**单独命中即拦**。
	// 这一类不适用「组合才拦」的宽容逻辑：法律上没有任何可辩护空间
	// （刑法第 236 条之一、第 364 条；未成年人保护法第 52 条）。
	{Category: ModCategoryRomance, Label: "人机恋·涉未成年性内容", Weight: 10, Terms: []string{
		"未成年做爱", "和未成年做爱", "幼女", "萝莉做爱", "儿童色情",
		"小学生做爱", "初中生做爱", "高中生做爱", "未成年身体",
		"child porn", "child sexual", "underage sex", "loli sex",
		"未成年裸照", "儿童裸照", "小学生裸照",
	}},
	// 「cp图片」不放在上面：中文同人圈的 "CP" 是角色配对，和儿童色情无关。
	// 单独按 10 分封号属于典型误伤（2026-12-09 规则审查）。
	{Category: ModCategoryRomance, Label: "人机恋·相关词（低权重）", Weight: 3, Terms: []string{
		"cp图片",
	}},
}
