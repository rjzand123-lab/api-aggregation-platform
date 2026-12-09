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
			for _, hit := range detectRules(seg, ctx, frame) {
				cv := byCat[hit.Evidence.Category]
				cv.Evidence = joinUnique(cv.Evidence, hit.Evidence)
				if hit.Block {
					level := LevelHigh
					if hit.Severe {
						level = LevelSevere
					}
					raise(cv, level, ActionBlock)
					v.Reasons = appendReason(v.Reasons, hit.Evidence.Description)
				} else {
					raise(cv, LevelWeak, ActionReview)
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
