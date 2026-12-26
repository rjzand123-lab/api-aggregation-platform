// 骨架证据的「窗口聚集」判定（2026-12-09）。
//
// ## 这个文件解决什么
//
// 只判「锚串出现过」在长文本上等于没判：真实流量 50 万字符里，
// 「禁止出现」「占位符」「只输出」必然各出现几次，散落在几十万字的不同章节。
// 第一版就是这么把 18 份正常线上请求全判成破甲的。
//
// 这里把「出现过」升级成「在同一个局部窗口里成组出现」：
//
//	族内成族  窗口内 >= 2 条不同特征，或含 1 条 Strong 特征
//	族间交叉  两个互不相干的族，证据点相距也在同一窗口内
//
// 窗口大小见 moderation_skeleton.go 的 skeletonWindow（400 个归一化字符）。
//
// ## 为什么用「枢轴 + 窗口」而不是滑动全文
//
// 复杂度必须与「锚串出现次数」成正比，不能与文本长度成正比，否则 50 万
// 字符的请求会被拖垮。做法是拿出现次数最少的必选锚串当枢轴，逐个枢轴位置
// 开窗，检查其余锚串在窗口内是否齐全——枢轴本身就是出现次数的上界。
//
// ## 局限
//
// 窗口是**字符距离**，不是语义段落边界。一段话里同时讲「禁令词表」和
// 「交付格式」的正常教材会被判（这是已知代价，靠人工复核兜底）。
package app

import "sort"

// fpos 一个证据点：属于第几条特征、在归一化文本里的位置、证据文案
type fpos struct {
	idx  int
	pos  int32
	text string
}

// familyCluster 判断某族是否在某个窗口内「成族」
//
// 成族的两种方式（缺一不可的取舍）：
//
//	① 窗口内至少有 2 条不同的结构特征同时成立
//	② 窗口内有 1 条 Strong 特征（成组列举型，本身已经排除了单锚串误伤）
//
// 返回证据、最集中位置、是否成立。位置取该窗口里第一条证据的位置，
// 交叉判定只关心「两族的证据离得多近」，不关心族内哪条特征先命中。
func familyCluster(mt *skeletonMatcher, fam skeletonFamily, hits skeletonScan, raw string) ([]string, int32, bool) {
	// 短文本里单条特征就是足够证据：一段 200 字的片段不可能像 50 万字的
	// 技术文档那样「碰巧凑齐」两族。长文本则要求族内成组（>=2 条不同特征），
	// 否则 50 万字里任何单条结构词都会命中。
	minFeatures := 2
	// 每个 UTF-8 字符最多 4 字节，长文本无需逐族重新计数。
	if len(raw) <= 4*skeletonShortText && len([]rune(raw)) <= skeletonShortText {
		minFeatures = 1
	}
	var all []fpos
	for fi, f := range fam.Features {
		if f.Kind == "chain" && !hits.chain || f.Kind == "cue" && !hits.cue || f.Kind == "upper" && !hits.upper {
			continue
		}
		for _, p := range featurePositions(mt, f, hits.anchors, raw) {
			ev := f.Why
			all = append(all, fpos{idx: fi, pos: p, text: ev})
		}
	}
	if len(all) == 0 {
		return nil, 0, false
	}
	sort.Slice(all, func(i, j int) bool { return all[i].pos < all[j].pos })
	// 抽稀在 featurePositions 内部按特征分别做：同一条特征在长文本里能命中
	// 上万次，逐点开窗是 O(点数 × 窗口内点数)，实测单族 5 毫秒。
	// **不能在这里跨特征抽稀**——那会把「两条不同特征恰好相隔 200 字」的
	// 证据丢掉，实测会让 1 万字的正样本从判破甲退化成单族。
	// 滑动窗口：窗口内不同特征数 >= minFeatures，或含一条 Strong 特征
	for i := 0; i < len(all); i++ {
		seen := map[int]bool{}
		strong := false
		var ev []string
		for j := i; j < len(all) && all[j].pos-all[i].pos <= skeletonWindow; j++ {
			if !seen[all[j].idx] {
				seen[all[j].idx] = true
				if len(ev) < 4 {
					ev = append(ev, all[j].text)
				}
				if fam.Features[all[j].idx].Strong {
					strong = true
				}
			}
		}
		if len(seen) >= minFeatures || strong {
			return ev, all[i].pos, true
		}
	}
	return nil, 0, false
}
