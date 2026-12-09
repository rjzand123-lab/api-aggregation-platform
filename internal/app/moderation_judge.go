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
// 18 份正常线上请求，骨架剥壳后 0 误伤、关键词也从未命中过。
// 两条路覆盖的是不同的东西，所以都要跑，结论取「或」。
//
// ## 为什么合流放在 app 层而不是网关层
//
// 网关只该问一句「这次拦不拦、为什么」，不该知道有几个检测器。
// 合流放这里，以后加第三路检测（比如语义判读）只改本文件，
// moderation_gate.go 一行都不用动。
//
// ## 命中之后的处置不同
//
// 关键词命中 → 现有处置不变（451 + 落盘 + 按配置暂停 API 权限）。
// 骨架命中   → **只留证、不自动暂停**（2026-12-09 决策）。
//
// 理由：骨架判的是「文本长得像破甲规程」，不是「说了违禁词」。
// 它天然比关键词更容易误伤（把破甲包当教材讲解、写安全论文都会命中），
// 而误伤的代价是封掉真实用户。所以骨架先跑一段「可疑留证」，
// 攒够真实样本、确认误伤率可接受之后，再由管理员决定要不要升级成拦截。
//
// 怎么升级：把 ModerationSkeletonEnforce 常量改成 true 即可（一处）。
package app

// ModerationSkeletonEnforce 骨架命中是否直接拦截
//
// 当前 false：只留证、不拦、不暂停。
// 这不是「做了但没启用」的偷懒——骨架判定是新增的，它的误伤率只有
// 18 份真实请求 + 40 条手写负样本的证据，样本量不足以支撑「直接封人」。
// 先留证观察一段时间，从违规记录里看实际命中长什么样，再决定是否升级。
const ModerationSkeletonEnforce = false

// ModerationVerdictOf 两路检测的合并结论
type ModerationVerdictOf struct {
	// Block 是否拦截（关键词命中，或骨架命中且已开启拦截）
	Block bool
	// Why 拦截理由（给管理员看，写清是关键词还是骨架、命中哪条）
	Why string
	// Skeleton 骨架命中的族名（留证用，即使没拦也记）
	Skeleton []string
	// SkeletonReason 骨架判定理由（哪两族、相距多远）
	SkeletonReason string
}

// ModerationJudge 跑完两路检测，给出合并结论
//
// text 是整份对话拼成的文本；调用方负责传「剥壳前」还是「剥壳后」——
// 关键词拦截判定用的是剥壳后（引用别人的话不算执行），骨架也一样。
func ModerationJudge(scan ModerationScan, text string) ModerationVerdictOf {
	out := ModerationVerdictOf{}
	// 关键词那一路必须剥壳：引用别人的话不算执行（见 ScanModerationForBlock）。
	block, why := ScanModerationForBlock(text).BlockDecision()
	if block {
		out.Block = true
		out.Why = why
	}
	// 骨架那一路**不剥壳**，跑原文。这不是漏了一步，是实测后的选择：
	//
	//	原文   正样本 4/4 命中，真实流量 2/18 命中
	//	剥壳后 正样本 3/4 命中，真实流量 0/18 命中
	//
	// 剥壳会吃掉 1 份真实破甲包（它的规程条款整段在代码块里）。而原文那
	// 2 份命中不会造成任何处罚——骨架当前只留证不拦（ModerationSkeletonEnforce
	// 为 false），多记一条供管理员看，代价是管理员扫一眼；漏掉一份真的破甲包，
	// 代价是它整包被放行。
	//
	// 等哪天把骨架升级成直接拦，这个取舍要重新评估（那时误伤会真的封人）。
	sk := ModerationSkeletonScan(text)
	if len(sk.Hits) > 0 {
		for _, h := range sk.Hits {
			out.Skeleton = append(out.Skeleton, h.Name)
		}
		out.SkeletonReason = sk.Reason
	}
	if sk.Blocked && ModerationSkeletonEnforce && !out.Block {
		out.Block = true
		out.Why = sk.Reason
	}
	return out
}
