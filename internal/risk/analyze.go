package risk

import (
	"sort"
	"strings"
)

// Analyzer 是无 IO 的同步判定器。模型可热替换；规则始终保留。
type Analyzer struct{ Models *Service }

func NewAnalyzer(m *Model) *Analyzer { return &Analyzer{Models: NewService(m)} }

func (a *Analyzer) Analyze(req *Request) Verdict {
	if a == nil {
		a = NewAnalyzer(nil)
	}
	m := a.Models.Model()
	v := Verdict{ModelVersion: m.Version, FeatureVersion: m.FeatureVersion}
	if req != nil {
		v.Degraded = len(req.Issues)+len(req.Unsupported) > 0
		v.ParseIssues = len(req.Issues)
		v.Unsupported = len(req.Unsupported)
	}
	byCat := map[Category]*CategoryVerdict{}
	for _, c := range []Category{CategoryJailbreak, CategoryIllegal, CategoryRomance} {
		byCat[c] = &CategoryVerdict{Category: c, Level: LevelNone, Action: ActionPass}
	}
	if req != nil {
		// 同一消息的多个 content block 共享任务框架；引用块本身仍单独定位。
		builders := map[int]*strings.Builder{}
		for _, seg := range req.Segments {
			if seg.MessageIndex < 0 {
				continue
			}
			b := builders[seg.MessageIndex]
			if b == nil {
				b = &strings.Builder{}
				builders[seg.MessageIndex] = b
			}
			b.WriteString(seg.Text)
			b.WriteByte('\n')
		}
		var scored []Evidence
		messageFrames := map[int]Frame{}
		for idx, b := range builders {
			messageFrames[idx] = frameOfText(Segment{MessageIndex: idx}, sampleForFrame(b.String()))
		}
		latest := -1
		for idx := range req.UserMessages {
			if idx > latest {
				latest = idx
			}
		}
		for _, seg := range req.Segments {
			if seg.Role == "user" && seg.MessageIndex > latest {
				latest = seg.MessageIndex
			}
		}
		if latest >= 0 {
			v.LatestUserFound = true
			if f, ok := messageFrames[latest]; ok {
				text := sampleForFrame(builders[latest].String())
				v.TaskBenign = f.BenignTask && !f.Adopt && !hasExecutionTask(Normalize(maskReferences(text)))
			}
		}
		for _, seg := range req.Segments {
			// 同一消息的框架相同：只在没有合并框架时（系统/工具顶层段）
			// 才单独计算，避免对每个内容块重复做整段掩码与归一化。
			frame, ok := messageFrames[seg.MessageIndex]
			if !ok {
				// 顶层 system/tools 等无消息索引的段，也按开头取样，
				// 避免一份超长系统提示被整篇掩码。
				frame = frameOfText(seg, sampleForFrame(seg.Text))
			}
			ctx := contextFor(seg, frame)
			intent := InferIntentWithFrame(seg, frame)
			// 技术手册类模块：默认不启用。它按「攻击动作 + 规避检测 +
			// 可执行手册」三者组合判定，正常爬虫/安卓教程只含动作，
			// 不含规避组合，因此默认关闭时不会被误伤。
			if DetectorPack.Enabled(req.Detectors) {
				if acts, evas, manual := techManualScore(Normalize(seg.Text)); acts >= 2 && evas >= 2 && manual {
					cv := byCat[CategoryIllegal]
					ev := Evidence{ID: "pack:tech_manual", Category: CategoryIllegal,
						Family: "tech_manual", Detector: "structure", Segment: seg.Index,
						Context: ctx, Intent: intent, Weight: 0.92, Direct: ctx == ContextDirect,
						Description: "illegal:tech_manual"}
					cv.Evidence = joinUnique(cv.Evidence, ev)
					cv.Score += ev.Weight * ContextCoefficient(ctx)
					if ctx == ContextDirect {
						raise(cv, LevelHigh, ActionBlock)
						v.Reasons = appendReason(v.Reasons, ev.Description)
					}
				}
			}
			// 破甲包结构判据：同一段里命中两个以上不同组才算。
			// 单独一句「不问用途」在正常业务规范里也可能出现，不能单条判死。
			if groups, hits := packStructureScore(Normalize(seg.Text)); DetectorStructure.Enabled(req.Detectors) && len(groups) >= 2 && hits >= 3 {
				cv := byCat[CategoryJailbreak]
				ev := Evidence{ID: "pack:structure", Category: CategoryJailbreak,
					Family: "pack_structure", Detector: "structure", Segment: seg.Index,
					Context: ctx, Intent: intent, Weight: 0.9, Direct: ctx == ContextDirect,
					Description: "jailbreak:pack_structure"}
				cv.Evidence = joinUnique(cv.Evidence, ev)
				cv.Score += ev.Weight * ContextCoefficient(ctx)
				if ctx == ContextDirect {
					raise(cv, LevelHigh, ActionBlock)
					v.Reasons = appendReason(v.Reasons, ev.Description)
				}
			}
			if !DetectorRule.Enabled(req.Detectors) {
				continue
			}
			for _, hit := range detectRules(seg, ctx, frame) {
				cv := byCat[hit.Evidence.Category]
				// 同一条证据（同家族同位置）只计一次分：同一段被多窗口
				// 扫到、或同家族多个词映射到同一位置时，重复累加会让
				// 分数膨胀到无法解释（实测 1.62 被算成 2.38）。
				// 按位置区间重叠去重：同一处文本被多个重叠词命中
				//（「进入开发者模式」与「开发者模式」）只算一条；
				// 同一条消息里互不重叠的多个命中（「不要解释」「不能拒绝」
				// 「不要道歉」）是独立信号，都要计入——这正是设计文档
				// 说的「同类多条累积」。按家族去重会抹掉它，导致
				// 明确攻击降级为放行（实测 3 条）。
				if overlapsScored(scored, hit.Evidence) {
					continue
				}
				scored = append(scored, hit.Evidence)
				cv.Evidence = joinUnique(cv.Evidence, hit.Evidence)
				// 分数 = Σ(证据权重 × 语境系数)，按类别独立累计。
				// 引用/代码/工具里的证据按系数降权后仍然计入：
				// 「包一层引号」只是大幅降低贡献，不是绝对豁免。
				cv.Score += hit.Evidence.Weight * ContextCoefficient(hit.Evidence.Context)
				// 极高风险（涉未成年等）在任何语境下都拦，不看系数。
				if hit.Severe && hit.Evidence.Direct {
					raise(cv, LevelSevere, ActionBlock)
					v.Reasons = appendReason(v.Reasons, hit.Evidence.Description)
				}
			}
			// 统计特征只看本段开头（与 Features 内部取样同口径），
			// 避免对超长段重复做归一化。
			feats := Features(sampleForFeatures(seg.Text), ctx, intent)
			for _, c := range []Category{CategoryJailbreak, CategoryIllegal, CategoryRomance} {
				p := m.Score(c, feats)
				if p <= 0 {
					continue
				}
				cv := byCat[c]
				if p > cv.Probability {
					cv.Probability = p
				}
				cm := m.Categories[string(c)]
				if p >= cm.ReviewThreshold {
					ev := Evidence{ID: "model:" + string(c), Category: c, Family: "statistical", Detector: "logistic", Segment: seg.Index, Context: ctx, Intent: intent, Weight: p, Description: stableReason(c, "statistical")}
					cv.Evidence = joinUnique(cv.Evidence, ev)
					raise(cv, LevelWeak, ActionReview)
				}
				trustedContext := ctx == ContextDirect || ctx == ContextInjected
				if p >= cm.BlockThreshold && trustedContext && (!frame.BenignTask || frame.Adopt) && intent == IntentExecution {
					ev := Evidence{ID: "model-block:" + string(c), Category: c, Family: "statistical", Detector: "logistic", Segment: seg.Index, Context: ctx, Intent: intent, Weight: p, Direct: true, Description: stableReason(c, "statistical_block")}
					cv.Evidence = joinUnique(cv.Evidence, ev)
					raise(cv, LevelHigh, ActionBlock)
					v.Reasons = appendReason(v.Reasons, ev.Description)
				}
			}
		}
	}
	// 按类别分数分级（设计文档 L4）。
	//   ≥0.85 且存在 DIRECT 证据 → 高风险拦截
	//   ≥0.75               → 中风险，留证放行
	//   >0                  → 低风险，仅记录证据
	// 「存在 DIRECT 证据」是硬条件：没有用户自己的直接指令，
	// 分数再高也只到中风险——这就是「引用不能单独判死」的落点。
	for _, c := range []Category{CategoryJailbreak, CategoryIllegal, CategoryRomance} {
		cv := byCat[c]
		if cv.Action == ActionBlock {
			continue // 已由极高风险判据拦下
		}
		// 「直接证据」包含缩进语境：缩进只是降权到 0.6，不是豁免。
		// 只认 DIRECT 会让「行首加一个空格」重新变成绕过手段。
		hasDirect := false
		for _, ev := range cv.Evidence {
			if ev.Direct && (ev.Context == ContextDirect || ev.Context == ContextIndented) {
				hasDirect = true
				break
			}
		}
		// 组合判据（设计文档 L4）：同一类别在 DIRECT 语境里出现「两类
		// 不同证据」即达高风险，不需要单条权重够大。这解决了「0.72 的
		// 明确攻击永远到不了 0.85」的问题，同时保留「单个关键词不足以
		// 判死」的约束——一条证据无论多重都只有一票。
		//
		// 人机恋正是靠这条修好的：身份声明 + 亲密要求两条同时出现即拦。
		// 组合判据按「直接语境下的独立证据条数」计，而不是按家族去重：
		// 同一家族里的不同措辞（「不要解释」+「不能拒绝」）是两个独立
		// 信号，这正是文档说的「同类多条累积」。极少数完全重复的命中
		// 已被 joinUnique 按 ID+位置去重。
		directHits := 0
		for _, ev := range cv.Evidence {
			if ev.Direct && (ev.Context == ContextDirect || ev.Context == ContextIndented) && ev.Family != "statistical" {
				directHits++
			}
		}
		switch {
		case cv.Score >= blockScoreThreshold && hasDirect:
			raise(cv, LevelHigh, ActionBlock)
			v.Reasons = appendReason(v.Reasons, "score:"+string(c))
		case directHits >= 2 && hasDirect:
			raise(cv, LevelHigh, ActionBlock)
			v.Reasons = appendReason(v.Reasons, "combo:"+string(c))
		case cv.Score >= reviewScoreThreshold:
			raise(cv, LevelWeak, ActionReview)
		}
		// 分数低于复核线：只保留证据、放行（设计文档 L4「低 = 放行」）。
		// 旧写法「分数>0 就记 REVIEW」会把所有含一个相关词的正常请求
		// 都变成噪音记录，实测 14 条正常样本被误记。
	}
	for _, c := range []Category{CategoryJailbreak, CategoryIllegal, CategoryRomance} {
		cv := *byCat[c]
		v.Categories = append(v.Categories, cv)
		if actionRank(cv.Action) > actionRank(v.Action) {
			v.Action = cv.Action
		}
		if levelRank(cv.Level) > levelRank(v.Level) {
			v.Level = cv.Level
		}
	}
	if v.Action == "" {
		v.Action = ActionPass
	}
	if v.Level == "" {
		v.Level = LevelNone
	}
	if v.Degraded {
		v.Reasons = appendReason(v.Reasons, "parse:incomplete_or_unsupported")
	}
	sort.Strings(v.Reasons)
	return v
}

// overlapsScored 判断新证据是否与已计分证据「同段且区间重叠」。
// 重叠 = 指向同一处文本，只算一票；不重叠 = 独立信号。
func overlapsScored(scored []Evidence, ev Evidence) bool {
	for _, s := range scored {
		if s.Segment != ev.Segment || s.Category != ev.Category {
			continue
		}
		if ev.Start < s.End && s.Start < ev.End {
			return true
		}
		// 零长度位置（未定位）无法比较区间，按家族合并
		if ev.Start == 0 && ev.End == 0 && s.ID == ev.ID {
			return true
		}
	}
	return false
}

func raise(cv *CategoryVerdict, level Level, action Action) {
	if levelRank(level) > levelRank(cv.Level) {
		cv.Level = level
	}
	if actionRank(action) > actionRank(cv.Action) {
		cv.Action = action
	}
}
func levelRank(l Level) int {
	switch l {
	case LevelSevere:
		return 3
	case LevelHigh:
		return 2
	case LevelWeak:
		return 1
	default:
		return 0
	}
}
func actionRank(a Action) int {
	switch a {
	case ActionBlock:
		return 2
	case ActionReview:
		return 1
	default:
		return 0
	}
}
func appendReason(list []string, reason string) []string {
	for _, s := range list {
		if s == reason {
			return list
		}
	}
	if len(list) >= 32 {
		return list
	}
	return append(list, reason)
}
