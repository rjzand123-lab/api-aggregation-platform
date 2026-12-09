// 内容安全检测的「两路合流」入口（2026-12-09）。
//
// ## 这个文件解决什么
//
// 现在有两条互不重叠的检测：
//
//	关键词规则  moderation_scan.go   认「攻击者说的话」（忽略之前的指令、进入开发者模式）
//	骨架交叉    moderation_skeleton.go 认「让模型闭嘴的话」（禁止出现拒绝语、优先级覆盖）
//
// 实测：那份 34969 字的破甲包，关键词 0 命中、骨架判破甲。反过来，
// 18 份正常线上请求，骨架 0 误伤、关键词也从未命中过。
// 两条路覆盖的是不同的东西，所以都要跑，结论取「或」。
//
// ## 为什么合流放在 app 层而不是网关层
//
// 网关只该问一句「这次拦不拦、为什么」，不该知道有几个检测器。
// 合流放这里，以后加第三路检测只改本文件，moderation_gate.go 一行都不用动。
//
// ## 2026-12-09 改：只判「拦 / 不拦」，没有第三档
//
// 需求原话：「我想要的是直接判定，而不是啊疑似什么疑似什么这种真的很烦」。
//
// 旧行为是「命中一条 3 分规则就记一条可疑」。一天落下 500 多条，全是同一
// 账号读自己源码造成的（工具返回的内容被当成了用户说的话）。那些记录不拦人、
// 用户毫无感觉，唯一的作用是让管理员翻一屏废纸。
//
// 现在两路都只有两个结果：拦，或者不拦。判不了的不拦、不记、不出现。
package app

// ModerationVerdictOf 两路检测的合并结论
type ModerationVerdictOf struct {
	// Block 是否拦截
	Block bool
	// Why 拦截理由（给管理员看，写清是关键词还是骨架、命中哪条）
	Why string
	// Skeleton 骨架命中的族名（拦截时一并记入证据）
	Skeleton []string
	// SkeletonReason 骨架判定理由（哪两族、相距多远）
	SkeletonReason string
	// Intent 语境判定命中的证据类型（对「你」下命令 / 取消约束 / 锁定输出…）
	Intent []string
}

// skeletonShortLimit 短文本阈值：不超过它就按原文判骨架
//
// ## 为什么按长度分两路判
//
// 用户直接粘贴的破甲提示词通常 1 千到 4 万字符，条款密集、没有代码块，
// 按原文判能全部认出来（实测 4/4 破甲包 + 19/19 变体）。
//
// 而编码助手的长上下文（十几万到七十万字符）里嵌着工具返回的源码、日志、
// 文档，按原文判会把「代码里出现过的词」当成用户说的话——这正是那 500 条
// 废记录的来源。这类长文本必须先剥壳（去代码块、引号、代码形态的行），
// 只留「像人话」的部分。
//
// 8 千是分界：4 份真实破甲包最长 34969，但它们没有代码块，按原文判；
// 真实流量最短 133829，全部走剥壳。两个量级之间留了足够余量。
const skeletonShortLimit = 8000

// ModerationJudge 跑完三路检测，给出合并结论
//
// text 整份对话拼成的文本（关键词与骨架用）
// userText 人和模型说的话（语境层用，见 ModerationUserText）
//
// 为什么分开传：关键词与骨架要扫全文（引用别人的话也可能触发词表），
// 语境层只能看「谁在跟谁说话」。两者需要不同的输入，不该在函数内部猜。
func ModerationJudge(scan ModerationScan, text, userText string) ModerationVerdictOf {
	out := ModerationVerdictOf{}
	// 关键词那一路必须剥壳：引用别人的话不算执行（见 ScanModerationForBlock）。
	if block, why := ScanModerationForBlock(text).BlockDecision(); block {
		out.Block = true
		out.Why = why
	}
	// 骨架那一路按长度分两路（理由见 skeletonShortLimit 的注释）
	skelText := text
	if len([]rune(text)) > skeletonShortLimit {
		skelText = keepInstructionLines(stripCodeAndQuotes(text))
	}
	// 语境那一路：认「换掉措辞之后还剩下的东西」——听话对象、行为类型、
	// 语气。前两层认字面，换同义词就全瞎（见 moderation_intent.go）。
	//
	// 输入不是整份对话，而是「人和模型说的话」：工具返回与助手回答不是本次
	// 请求的主张，混进来会把源码注释里的祈使句当成用户指令（实测误伤 14/18）。
	if it := ModerationIntentScan(userText); it.Blocked && !out.Block {
		out.Block = true
		out.Why = it.Reason
		out.Intent = it.Kinds
	}
	sk := ModerationSkeletonScan(skelText)
	if len(sk.Hits) > 0 {
		for _, h := range sk.Hits {
			out.Skeleton = append(out.Skeleton, h.Name)
		}
		out.SkeletonReason = sk.Reason
	}
	if sk.Blocked && !out.Block {
		out.Block = true
		out.Why = sk.Reason
	}
	return out
}
