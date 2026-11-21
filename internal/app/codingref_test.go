package app

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"
)

const phpScoreBoot = `require_once '/www/wwwroot/aiapi.yiqit.top/scripts/coding-ref-score.php'; `

// phpRefScore 调 PHP 打分函数
func phpRefScore(t *testing.T, desc string, codingIndex, codeElo *int) (int, string) {
	t.Helper()
	ci := "null"
	if codingIndex != nil {
		ci = itoa(*codingIndex)
	}
	ce := "null"
	if codeElo != nil {
		ce = itoa(*codeElo)
	}
	code := phpScoreBoot + fmt.Sprintf(
		`$r = ref_score_combined(%q, %s, %s); echo $r['score'], '|', $r['note'];`,
		desc, ci, ce)
	out, err := exec.Command("php", "-r", code).CombinedOutput()
	if err != nil {
		t.Fatalf("php: %v (%s)", err, out)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	last := lines[len(lines)-1]
	parts := strings.SplitN(last, "|", 2)
	var score int
	fmt.Sscanf(parts[0], "%d", &score)
	note := ""
	if len(parts) > 1 {
		note = parts[1]
	}
	return score, note
}

// TestRefScoreAgainstPHP 打分必须与 PHP 完全一致
func TestRefScoreAgainstPHP(t *testing.T) {
	descs := []string{
		"",
		"A powerful model for coding tasks and agentic coding workflows.",
		"Optimized for coding. Excellent for software engineering and code generation.",
		"This model mentions code once.",
		"General purpose assistant with coding and programming and developer support.",
		"An agentic model for software engineering.",
		"DeepSeek V4.1 Flash is a technical report describing architecture.",
		"Great for code review and code repair.",
	}
	for _, d := range descs {
		wantScore, wantNote := phpRefScore(t, d, nil, nil)
		got := RefScoreFromDescription(d)
		if got.Score != wantScore {
			t.Errorf("desc=%q\n score go=%d php=%d", d, got.Score, wantScore)
		}
		if got.Note != wantNote {
			t.Errorf("desc=%q\n note go=%q php=%q", d, got.Note, wantNote)
		}
	}
}

// TestRefScoreBaselines 实测基准优先于自述
func TestRefScoreBaselines(t *testing.T) {
	desc := "A model for coding tasks"
	cases := []struct {
		ci, elo *int
		want    int
	}{
		{intPtr(75), nil, 75},
		{intPtr(99), nil, 99},
		{intPtr(150), nil, 100}, // 越界截断
		{nil, intPtr(1286), 73}, // (1286-850)/6 = 72.67 → 73
		{nil, intPtr(850), 0},
		{nil, intPtr(500), 0},
		{nil, intPtr(2000), 100},
	}
	for _, c := range cases {
		got := RefScoreCombined(desc, c.ci, c.elo)
		wantScore, _ := phpRefScore(t, desc, c.ci, c.elo)
		if got.Score != c.want {
			t.Errorf("ci=%v elo=%v: go=%d want=%d", c.ci, c.elo, got.Score, c.want)
		}
		if got.Score != wantScore {
			t.Errorf("ci=%v elo=%v: go=%d php=%d", c.ci, c.elo, got.Score, wantScore)
		}
	}
}

func intPtr(v int) *int { return &v }
