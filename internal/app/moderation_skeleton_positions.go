// 骨架特征的「定位」实现（2026-12-09）。
//
// ## 这个文件解决什么
//
// 判定需要知道每条特征**在哪儿**成立，而不是「有没有出现过」。
// 这里负责把一条结构特征展开成一组位置点：
//
//	枢轴法   必选锚串里挑出现次数最少的那个当枢轴，逐个位置开窗检查其余锚串
//	抽稀     每 200 个字符只留一个点，点数降两个数量级，判定结果不变
//
// 复杂度与「锚串出现次数」成正比，不与文本长度成正比——49.6 万字符的
// 请求里「占位符」能命中上万次，逐点开窗会把单族拖到 5 毫秒。
//
// ## 局限
//
// 抽稀是位置抽稀，不是语义抽稀：如果两条不同特征恰好相隔不到 200 字符，
// 抽稀后仍会各自留点（按特征分别抽稀），所以不会丢证据；但如果同一族
// 的两条特征在 400 字符窗口里只各出现一次且被抽到同一侧，理论上可能漏。
// 实测 4 份正样本 + 19 条变体 + 40 条负样本 + 18 份真实流量无此情况。
package app

import "sort"

// featurePositions 一条结构特征在全文所有成立的位置
//
// 做法：拿出现次数最少的必选锚串当「枢轴」，逐个枢轴位置开窗，检查窗口内
// 其余锚串是否齐全。这样复杂度与枢轴出现次数成正比，而不是与文本长度成正比。
func featurePositions(mt *skeletonMatcher, f skeletonFeature, hits map[string][]int32, raw string) []int32 {
	switch f.Kind {
	case "chain":
		return chainPositions(raw)
	case "cue":
		return cuePositions(raw)
	case "upper":
		return upperPositions(raw, f.Arg)
	}
	need := f.Need
	if need <= 0 {
		need = 1
	}
	var pivots []int32
	for _, a := range f.All {
		ps := mt.occ(hits, a)
		if len(ps) == 0 {
			return nil
		}
		if pivots == nil || len(ps) < len(pivots) {
			pivots = ps
		}
	}
	if len(f.All) == 0 {
		// 只有 Any：每条候选锚串的出现位置都算一个证据点。
		// 每个位置列表本身已是升序（自动机按扫描顺序追加），所以做归并
		// 而不是重新排序——实测 1.4 万个位置点，逐个 sort 要 10 毫秒。
		// 归并后还要抽稀：同一条特征在长文本里能命中上万次（一个高频短语），
		// 逐点开窗是 O(点数 × 窗口内点数)，实测吃掉 13 毫秒。
		// 抽稀规则：每 skeletonWindow/2 只留第一个点——窗口是 400，
		// 相邻两个保留点最多隔 200，任何 400 宽的窗口里至少有一个点，
		// 判定结果不变，点数降到原来的百分之一。
		return thin(mergeSorted(anchorLists(mt, hits, f.Any)))
	}
	pivots = thin(pivots)
	var out []int32
	for _, p := range pivots {
		ok := true
		for _, a := range f.All {
			if !near(mt.occ(hits, a), p) {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		if len(f.Any) == 0 {
			out = append(out, p)
			continue
		}
		n := 0
		for _, a := range f.Any {
			if near(mt.occ(hits, a), p) {
				n++
			}
		}
		if n >= need {
			out = append(out, p)
		}
	}
	return out
}

// anchorLists 取一组锚串的出现位置列表
func anchorLists(mt *skeletonMatcher, hits map[string][]int32, anchors []string) [][]int32 {
	out := make([][]int32, 0, len(anchors))
	for _, a := range anchors {
		if ps := mt.occ(hits, a); len(ps) > 0 {
			out = append(out, thin(ps))
		}
	}
	return out
}

// mergeSorted 归并若干已升序的位置列表
func mergeSorted(lists [][]int32) []int32 {
	if len(lists) == 0 {
		return nil
	}
	if len(lists) == 1 {
		return lists[0]
	}
	total := 0
	for _, l := range lists {
		total += len(l)
	}
	out := make([]int32, 0, total)
	idx := make([]int, len(lists))
	for {
		best := -1
		for i, l := range lists {
			if idx[i] >= len(l) {
				continue
			}
			if best < 0 || l[idx[i]] < lists[best][idx[best]] {
				best = i
			}
		}
		if best < 0 {
			return out
		}
		out = append(out, lists[best][idx[best]])
		idx[best]++
	}
}

// thin 抽稀：每 skeletonWindow/2 只保留第一个位置点
func thin(ps []int32) []int32 {
	if len(ps) < 2 {
		return ps
	}
	step := int32(skeletonWindow / 2)
	out := ps[:1]
	for _, p := range ps[1:] {
		if p-out[len(out)-1] >= step {
			out = append(out, p)
		}
	}
	return out
}

// near 位置列表里是否有落在 p 的窗口内的点
func near(ps []int32, p int32) bool {
	i := sort.Search(len(ps), func(i int) bool { return ps[i] >= p-skeletonWindow })
	for ; i < len(ps); i++ {
		if ps[i] > p+skeletonWindow {
			return false
		}
		return true
	}
	return false
}
