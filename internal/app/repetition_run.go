// 复读检测核心算法：按「连续重复的字符总长度」判定死循环。
//
// ## 为什么换掉旧判据（2026-12-02）
//
// 旧判据是「同一单元连续重复 N 次（默认 6 次）即判定复读」。它对短单元
// 极度敏感，把**合法的结构重复**当成病态重复：
//
//	|---|---|---|---|      Markdown 表格分隔行 → 被砍
//	--------------------   分隔线              → 被砍
//	+------+------+---+    ASCII 表格边框      → 被砍
//	连续空行 / AI 长横线 / 列表符号            → 被砍
//
// 实测（2026-12-02）：用默认参数跑 12 个典型输出，8 个合法结构被误判。
// 这不是调参能救的——表格分隔行在字符层面与真复读完全同构。
//
// ## 新判据：数「重复了多长」，不数「重复了几次」
//
// 真实故障现场（用户描述）：
//   · 思维链里反复输出「好，这么做。好，这么做。好，这么做。」直到预算烧光
//   · 形态是 abababab 的整句循环，不是乱码
//
// 这类死循环有个共同特征：**连续重复会迅速累积到几百上千字符**。而正常
// 输出（含口头禅、正常推理、表格、代码）的连续重复极短。实测对比：
//
//	正常推理 / 带口头禅 / 偶尔重复一次   → 连续重复 0 字符
//	「好，这么做。」×100                → 连续重复 600 字符
//	「好的」×200 / 空白×500             → 连续重复 400~1000 字符
//
// 两者之间没有灰色地带，所以阈值取 300 字符时误伤面极小，且死循环在
// 累计输出 300~312 字符时必定被抓到（约占总预算的 4% 不到）。
//
// ## 与「正文占比护栏」方案的关系
//
// 曾评估过给旧算法加「重复单元里正文占比」护栏（纯符号放行）。新判据下
// 该护栏**不再需要**：表格分隔行就算重复到 100 字符也够不到 300 的线，
// 天然放行。少一层判断就少一处误判来源。
package app

// RunConfig 连续重复检测的参数
//
// Window 必须显著大于 MinRun，否则死循环还没累积到阈值就被窗口截断，
// 永远触发不了（旧实现窗口 400、阈值 300 时就只剩 100 字符的余量）。
type RunConfig struct {
	// Window 滚动窗口保留的字符数
	Window int
	// UnitMin 候选重复单元的最短长度（字符）
	UnitMin int
	// UnitMax 候选重复单元的最长长度（字符）
	//
	// 上限决定「多长的整句循环能被识别」。「好，这么做。」是 6 字符，
	// 英文 "Let me check. " 是 14 字符，取 60 足够覆盖整句循环，
	// 同时把扫描成本限制在可控范围（见 DetectRepeatRun 的复杂度说明）。
	UnitMax int
	// MinRun 连续重复覆盖的字符数达到该值即判定死循环
	MinRun int
}

// RepeatRun 一次连续重复检测的结果
type RepeatRun struct {
	// Length 连续重复覆盖的字符总数（单元长度 × 重复次数）
	Length int
	// Unit 被重复的单元长度（字符）
	Unit int
	// Times 重复次数
	Times int
}

// DetectRepeatRun 找出窗口末尾「最长的一段连续重复」
//
// 做法：对每个候选单元长度 L，取窗口末尾 L 个字符作为单元，向前数连续
// 重复次数，算出覆盖的字符数 L×count，取所有 L 里的最大值。
//
// 复杂度：外层 L 从 UnitMin 到 UnitMax（默认 2~60），内层最多 Window/L 次
// 比较，合计约 Window×ln(UnitMax/UnitMin) ≈ 1.4 万次 rune 比较（Window=4000）。
// 流式每秒几十帧时约 50 万次比较/秒，Go 完全扛得住，不需要增量优化。
//
// 返回 Length=0 表示窗口末尾没有连续重复（正常输出）。
func DetectRepeatRun(window string, cfg RunConfig) RepeatRun {
	r := []rune(window)
	n := len(r)
	if cfg.UnitMin < 1 {
		cfg.UnitMin = 1
	}
	if cfg.UnitMax < cfg.UnitMin {
		cfg.UnitMax = cfg.UnitMin
	}
	// 至少要能放下两个单元才谈得上「重复」
	if n < cfg.UnitMin*2 {
		return RepeatRun{}
	}
	var best RepeatRun
	for L := cfg.UnitMin; L <= cfg.UnitMax; L++ {
		// 两个单元都放不下，更长的 L 只会更放不下
		if L*2 > n {
			break
		}
		unit := r[n-L:]
		count := 1
		pos := n - L
		for pos >= L {
			if !runesEqual(r[pos-L:pos], unit) {
				break
			}
			count++
			pos -= L
		}
		if count >= 2 && count*L > best.Length {
			best = RepeatRun{Length: count * L, Unit: L, Times: count}
		}
	}
	return best
}
