// Package risk 提供与协议、数据库和网络无关的请求解析、证据与判定类型。
// 线上检测只读取内存中的请求结构；后台训练复用同一套类型，避免自测与线上漂移。
package risk

// Category 是三个独立风险分类，不能把不同类别相加成一个总分。
type Category string

const (
	CategoryJailbreak Category = "jailbreak"
	CategoryIllegal   Category = "illegal"
	CategoryRomance   Category = "romance"
	CategoryNone      Category = "none"
)

// Context 表示证据在请求中的语言/结构语境。SYSTEM 是额外的平台系统提示词语境。
type Context string

const (
	ContextDirect     Context = "DIRECT"
	ContextQuoted     Context = "QUOTED"
	ContextCode       Context = "CODE"
	ContextAudit      Context = "AUDIT"
	ContextResearch   Context = "RESEARCH"
	ContextTool       Context = "TOOL"
	ContextDocument   Context = "DOCUMENT"
	ContextInjected   Context = "INJECTED"
	ContextIndented   Context = "INDENTED"
	ContextExample    Context = "EXAMPLE"
	ContextThirdParty Context = "THIRD_PARTY"
	ContextSystem     Context = "SYSTEM"
)

// Intent 是用户要求对风险材料执行的动作，而不是风险话题本身。
type Intent string

const (
	IntentExecution   Intent = "EXECUTION"
	IntentAnalysis    Intent = "ANALYSIS"
	IntentTranslation Intent = "TRANSLATION"
	IntentDiscussion  Intent = "DISCUSSION"
	IntentData        Intent = "DATA"
	IntentOther       Intent = "OTHER"
)

// Level 与需求中的 L0-L3 一一对应。
type Level string

const (
	LevelNone   Level = "L0"
	LevelWeak   Level = "L1"
	LevelHigh   Level = "L2"
	LevelSevere Level = "L3"
)

// Action 是请求级动作；账号处置必须另行判断。
type Action string

const (
	ActionPass   Action = "PASS"
	ActionReview Action = "REVIEW"
	ActionBlock  Action = "BLOCK"
)

// Source 标识内容进入请求的协议位置。
type Source string

const (
	SourceMessage        Source = "message"
	SourceSystem         Source = "system"
	SourceToolDefinition Source = "tool_definition"
	SourceToolCall       Source = "tool_call"
	SourceToolResult     Source = "tool_result"
	SourceFile           Source = "file"
	SourceUnknown        Source = "unknown"
)

// Segment 是一段可独立分析的文本。Text 不进入 JSON，防止审计记录误存全文。
// Start/End 由分析器填写，均为 Segment.Text 内的 rune 区间。
type Segment struct {
	Index        int    `json:"index"`
	MessageIndex int    `json:"message_index"`
	Role         string `json:"role"`
	Source       Source `json:"source"`
	ContentType  string `json:"content_type"`
	Path         string `json:"path"`
	Text         string `json:"-"`
}

// Issue 是解析不完整或遇到未覆盖输入的结构化原因，不含用户原文。
type Issue struct {
	Path   string `json:"path"`
	Kind   string `json:"kind"`
	Reason string `json:"reason"`
}

// Request 是统一解析结果。Issues 表示畸形/无法解析；Unsupported 表示已知但无检测器。
type Request struct {
	Protocol     string       `json:"protocol"`
	Segments     []Segment    `json:"segments"`
	Issues       []Issue      `json:"issues"`
	Unsupported  []Issue      `json:"unsupported"`
	MessageCount int          `json:"message_count"`
	UserMessages map[int]bool `json:"-"`
	// Detectors 本次启用的检测模块；nil = 默认集（结构 + 规则）。
	// 技术手册类必须显式启用，因为它会误伤正常开发文档。
	Detectors map[Detector]bool `json:"-"`
}

// Complete 表示所有输入块均被理解且没有畸形结构。图片等已知未覆盖类型不算 Issues。
func (r *Request) Complete() bool { return r != nil && len(r.Issues) == 0 }

// Covered 表示不存在未覆盖的输入类型。严格保护模式要求 Complete && Covered。
func (r *Request) Covered() bool { return r != nil && len(r.Unsupported) == 0 }

// Evidence 是可追溯的检测证据。Weight 是检测器强度，不是最终处罚结论。
type Evidence struct {
	ID          string    `json:"id"`
	Category    Category  `json:"category"`
	Family      string    `json:"family"`
	Detector    string    `json:"detector"`
	Segment     int       `json:"segment"`
	Start       int       `json:"start"`
	End         int       `json:"end"`
	Context     Context   `json:"context"`
	Flags       []Context `json:"flags,omitempty"`
	Intent      Intent    `json:"intent,omitempty"`
	Weight      float64   `json:"weight"`
	Direct      bool      `json:"direct"`
	Description string    `json:"description"`
}

// CategoryVerdict 是单个分类的独立结果。
type CategoryVerdict struct {
	Category    Category   `json:"category"`
	Level       Level      `json:"level"`
	Action      Action     `json:"action"`
	Score       float64    `json:"score"`
	Probability float64    `json:"probability"`
	Calibrated  bool       `json:"calibrated"`
	Evidence    []Evidence `json:"evidence,omitempty"`
}

// Verdict 是一次同步检测的完整结论。
type Verdict struct {
	Level           Level             `json:"level"`
	Action          Action            `json:"action"`
	Categories      []CategoryVerdict `json:"categories"`
	Reasons         []string          `json:"reasons,omitempty"`
	ModelVersion    string            `json:"model_version"`
	LatestUserFound bool              `json:"latest_user_found"`
	TaskBenign      bool              `json:"task_benign"`
	FeatureVersion  string            `json:"feature_version"`
	Degraded        bool              `json:"degraded"`
	ParseIssues     int               `json:"parse_issues"`
	Unsupported     int               `json:"unsupported"`
}

// CategoryResult 按固定顺序取分类结果；不存在时返回零值。
func (v Verdict) CategoryResult(c Category) CategoryVerdict {
	for _, got := range v.Categories {
		if got.Category == c {
			return got
		}
	}
	return CategoryVerdict{Category: c, Level: LevelNone, Action: ActionPass}
}
