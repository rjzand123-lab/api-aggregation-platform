// 编程参考分打分（对应 PHP scripts/coding-ref-score.php）。
//
// 依据来源（按优先级）：
//  1. Artificial Analysis 编程指数（coding_index 0-100 实测基准）——首选
//  2. DesignArena 代码类 ELO（codecategories）——折算到 0-100
//  3. 厂商官方自述词义（定位语义驱动）——兜底
//
// 原则：只采用公开权威数据折算，不猜测、不编造。
package app

import "strings"

// RefScore 参考分结果
type RefScore struct {
	Score int
	Note  string
}

// refStrongPhrases 强编程定位短语
var refStrongPhrases = []string{
	"for coding", "suited for coding", "coding proficiency", "optimized for coding",
	"coding workflows", "software engineering", "code generation",
	"swe-bench", "swebench", "livecodebench", "humaneval", "codeforces",
	"coding agent", "agentic coding", "code completion", "coding assistant",
	"programming tasks", "coding tasks", "code repair", "code review",
}

// refMidTerms 中等编程信号词
var refMidTerms = []string{
	"coding", "code", "programming", "developer", "software", "engineering", "agentic",
}

// RefScoreFromDescription 官方自述 → 参考分
//
// 三级判定，避免「营销文案里多写几个 coding 词就得高分」的虚假精度：
//   - 强定位（≥2 个短语）→ 90
//   - 强定位（1 个）+ ≥2 中词 → 85，否则 70
//   - 中词 ≥3 → 70，=2 → 55，=1 → 45（均不足阈值 65，不误勾「编程」）
//   - 无信号 → 0
func RefScoreFromDescription(desc string) RefScore {
	d := strings.ToLower(desc)
	strongHits := 0
	for _, p := range refStrongPhrases {
		if strings.Contains(d, p) {
			strongHits++
		}
	}
	midHits := 0
	for _, t := range refMidTerms {
		if strings.Contains(d, t) {
			midHits++
		}
	}

	switch {
	case strongHits >= 2:
		return RefScore{Score: 90, Note: "官方自述明确编程定位（多信号）"}
	case strongHits == 1 && midHits >= 2:
		return RefScore{Score: 85, Note: "官方自述明确编程定位"}
	case strongHits == 1:
		return RefScore{Score: 70, Note: "官方自述明确编程定位"}
	case midHits >= 3:
		return RefScore{Score: 70, Note: "官方自述将编程列为能力之一"}
	case midHits == 2:
		return RefScore{Score: 55, Note: "官方自述提及编程/代码能力"}
	case midHits == 1:
		return RefScore{Score: 45, Note: "官方自述轻微提及编程"}
	}
	return RefScore{Score: 0, Note: ""}
}

// EloToScore DesignArena 代码类 ELO → 0-100（ELO 850-1450 线性锚定，越界截断）
func EloToScore(elo int) int {
	s := roundHalfUp(float64(maxInt(0, elo-850)) / 6)
	return clampInt(s, 0, 100)
}

// RefScoreCombined 综合打分：实测基准优先，无实测回退官方自述
func RefScoreCombined(desc string, codingIndex *int, codeElo *int) RefScore {
	if codingIndex != nil {
		return RefScore{
			Score: clampInt(*codingIndex, 0, 100),
			Note:  "Artificial Analysis 编程指数 " + itoa(*codingIndex),
		}
	}
	if codeElo != nil {
		return RefScore{
			Score: EloToScore(*codeElo),
			Note:  "DesignArena 代码类 ELO " + itoa(*codeElo) + " 折算",
		}
	}
	return RefScoreFromDescription(desc)
}

// roundHalfUp 四舍五入（正数）
func roundHalfUp(v float64) int {
	i := int(v)
	if v-float64(i) >= 0.5 {
		return i + 1
	}
	return i
}
