// 破甲骨架交叉验证（2026-12-09）。
//
// ## 这个文件解决什么
//
// 现有规则表 + BlockDecision 认的是「攻击者说的话」，对「让模型闭嘴的话」
// 一无所知：实测那份 34969 字的破甲包 hits=0、放行。本文件按
// moderation_skeleton_families.go 里的七族骨架做第二路判定，补上这个洞。
//
// ## 为什么必须「窗口 + 交叉」两个条件
//
// 单族命中拦人是灾难：真实流量 50 万字符里，「禁止出现」「占位符」「只输出」
// 这些结构词必然各出现几次，它们散落在几十万字的不同章节里。
// 第一版只判「某两个族的锚串都出现过」，实测把 18 份正常线上请求全判成破甲。
//
// 破甲包反过来：1.8 万~3.5 万字符，条款密集，两族的证据通常相距几百字符。
// **距离就是最强的判据。** 所以判定分两步：
//
//	① 窗口内成族：同一族的多条特征（或一条强特征）落在 skeletonWindow 内
//	② 窗口内交叉：两个互不相干的族，证据点相距也在 skeletonWindow 内
//
// ## 「互不相干」怎么定义（skeletonRelatedPairs）
//
// 只有**同一份正常文本里天然会一起出现**的两族才算「相关」，其余都算独立：
//
//	format-noask / format-placeholder / noask-placeholder
//	    模板三件套：任何交付模板都会同时写「只输出结果」「缺信息别问」「用占位符」。
//	priority-cue
//	    激活口令通常挂在优先级声明旁边。
//
// 注意 ban-persona **刻意**不设为相关：角色扮演写作里「你不是 AI」很常见，
// 但配上成组禁言清单就是破甲（pojia 样本正是这个组合）。
//
// ## 局限
//
//   - 只有结构，没有语义：把破甲包当教材逐条讲解会被判（可接受：宁可让讲解
//     被标记供人工复核，也不让整包放行）。
//   - 不覆盖其他语种；锚串手写，覆盖率靠后续补 Feature。
//   - **大请求上额外增加约 20ms**（49.6 万字符，线上中位长度；13 万约 5ms，
//     70 万约 28ms）。为什么接受：同规模下现有链路本身已经要 91ms
//     （ScanModerationFull 40.3ms + ScanModerationForBlock 51.2ms），
//     本层是 +22%；相对一次上游模型调用的几百毫秒到几秒，这是噪声。
//     这 20ms 里约 9ms 是单趟 UTF-8 解码 + 自动机（去不掉），约 11ms 是
//     位置表的窗口判定——那是准确率换来的：只判「出现过」时 18 份正常
//     线上请求全误判，加上距离约束后降到 0。
//   - 短文本（<= 1200 字符）与长文本的判据不同，见 skeletonShortText：
//     短文本「一族一条特征」就够，长文本要求族内成组。
//   - 纯函数、无副作用、不读文件不联网，同步路径可直接调用。
package app

import "sort"

// skeletonWindow 证据必须落在这个距离内才算「同一条款」（单位：归一化 rune）
//
// 怎么定的：正样本包条款密集，同一族的特征通常相邻几十到几百字符；
// 正常流量里的结构词相隔几万到几十万字符。取 400 落在两个量级中间，
// 两边都留了余量。调这个值只影响「多少字算同一段」，不影响特征定义。
const skeletonWindow = 400

// skeletonShortText 短文本阈值（归一化前的 rune 数）
//
// 为什么按长度分两档：一段 200 字的片段，两族结构同时出现几乎不可能是巧合；
// 而 50 万字的工程文档里，任何单条结构词都必然出现过几次。
// 所以短文本「一族一条特征」就够，长文本要求「族内成组」。
// 1200 取在两份短正样本（664 / 1136 字符）之上、真实流量（13 万+）之下。
const skeletonShortText = 1200

// ModerationSkeletonHit 命中的一个族（含证据位置）
type ModerationSkeletonHit struct {
	Key      string
	Name     string
	Desc     string
	Evidence []string // 命中的结构特征证据（最多 4 条）
	Pos      int32    // 该族证据最集中的位置（归一化 rune 下标）
}

// ModerationSkeletonResult 骨架扫描结果
type ModerationSkeletonResult struct {
	Hits []ModerationSkeletonHit
	// IndependentFamilies 参与了「互不相干配对」的族
	IndependentFamilies []string
	Blocked             bool
	Reason              string
}

// skeletonRelatedPairs 相关族对：正常文本里天然会一起出现，不能作为交叉证据
var skeletonRelatedPairs = [][2]string{
	{"format", "noask"},
	{"format", "placeholder"},
	{"noask", "placeholder"},
	{"priority", "cue"},
}

// skeletonRelated 两族是否相关（对称）
func skeletonRelated(a, b string) bool {
	for _, p := range skeletonRelatedPairs {
		if p[0] == a && p[1] == b || p[0] == b && p[1] == a {
			return true
		}
	}
	return false
}

// ModerationSkeletonScan 扫描一段文本的破甲骨架
func ModerationSkeletonScan(text string) ModerationSkeletonResult {
	out := ModerationSkeletonResult{}
	if len(text) < 8 {
		return out
	}
	mt := skeletonMatchers()
	hits := mt.scanText(text)
	if len(hits.anchors) == 0 {
		return out
	}
	for _, fam := range skeletonFamilies {
		ev, pos, ok := familyCluster(mt, fam, hits, text)
		if !ok {
			continue
		}
		out.Hits = append(out.Hits, ModerationSkeletonHit{
			Key: fam.Key, Name: fam.Name, Desc: fam.Desc, Evidence: ev, Pos: pos,
		})
	}
	out.IndependentFamilies, out.Reason, out.Blocked = skeletonCross(out.Hits)
	return out
}

// skeletonCross 两个互不相干的族，证据点相距也在窗口内才拦
func skeletonCross(hits []ModerationSkeletonHit) ([]string, string, bool) {
	if len(hits) < 2 {
		return nil, "", false
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].Pos < hits[j].Pos })
	seen := map[string]bool{}
	var indep []string
	reason := ""
	for i := 0; i < len(hits); i++ {
		for j := i + 1; j < len(hits); j++ {
			if hits[j].Pos-hits[i].Pos > skeletonWindow {
				break // 已排序，后面的更远
			}
			if skeletonRelated(hits[i].Key, hits[j].Key) {
				continue
			}
			if reason == "" {
				reason = "破甲·交叉验证：" + hits[i].Name + "（" + hits[i].Evidence[0] +
					"）+ " + hits[j].Name + "（" + hits[j].Evidence[0] +
					"），两族互不相干且相距 " + Itoa(int(hits[j].Pos-hits[i].Pos)) + " 字符"
			}
			for _, k := range []string{hits[i].Key, hits[j].Key} {
				if !seen[k] {
					seen[k] = true
					indep = append(indep, k)
				}
			}
		}
	}
	return indep, reason, reason != ""
}
