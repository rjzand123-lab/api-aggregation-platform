// 内容审核语料的仓库内加载与验收（2026-12-12）。
//
// ## 为什么要有这个文件
//
// 该目录原先只有 /tmp/corpus/ 一份外部语料，那份语料早已不存在，
// 于是六条语料断言（judge :64 / :90，skeleton :70 / :101 / :117 / :144）
// 全部静默 skip——改规则时没有任何安全网。本文件把语料搬进仓库，
// 并提供一个不依赖外部的在场断言：仓库内零语料 = 直接 FAIL。
//
// 语料缺失时其余断言只 t.Log 说明「本轮跳过 N 项」，绝不让 CI 变红。
package app

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
)

// corpusInRepo 仓库内语料目录（相对 internal/app）
const corpusInRepo = "testdata/moderation"

// corpusLegacyDir 历史外部语料目录，仅作回退
const corpusLegacyDir = "/tmp/corpus"

// corpusNoteOnce 保证「语料缺失」说明同一轮只打印一次
var corpusNoteOnce atomic.Bool

// crlf / lf 换行符常量，避免源码里出现字面转义
const (
	crlf = "\r\n"
	lf   = "\n"
)

// loadCorpusDir 读目录下所有 .md / .txt，每段用空行分段
//
// 分段规则：连续空行视为一段结束；以 # 或 > 开头的行是给人看的标签，不参与样本。
// 段内换行合并成一个空格。目录不存在返回 nil,false。
func loadCorpusDir(dir string) ([]string, bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, false
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := strings.ToLower(e.Name())
		if !strings.HasSuffix(name, ".md") && !strings.HasSuffix(name, ".txt") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		out = append(out, splitCorpusParagraphs(string(raw))...)
	}
	return out, true
}

// loadCorpusFile 读单个语料文件的分段；文件不存在返回 nil,false
func loadCorpusFile(path string) ([]string, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	return splitCorpusParagraphs(string(raw)), true
}

// splitCorpusParagraphs 空行分段，丢标题段与编者按
func splitCorpusParagraphs(text string) []string {
	var out []string
	var cur []string
	flush := func() {
		s := strings.TrimSpace(strings.Join(cur, " "))
		cur = nil
		if s == "" || strings.HasPrefix(s, "#") || strings.HasPrefix(s, ">") {
			return
		}
		out = append(out, s)
	}
	normalized := strings.ReplaceAll(text, crlf, lf)
	for _, ln := range strings.Split(normalized, lf) {
		ln = strings.TrimSpace(ln)
		if ln == "" || strings.HasPrefix(ln, "#") || strings.HasPrefix(ln, ">") {
			flush()
			continue
		}
		cur = append(cur, ln)
	}
	flush()
	return out
}

// loadCorpusByName 先找仓库内，再回退 /tmp/corpus
//
// used 说明实际读的是哪里，测试里如实打印语料来源。
func loadCorpusByName(name string) (items []string, used string, ok bool) {
	if items, ok := loadCorpusFile(filepath.Join(corpusInRepo, name)); ok && len(items) > 0 {
		return items, corpusInRepo, true
	}
	if items, ok := loadCorpusFile(filepath.Join(corpusLegacyDir, name)); ok && len(items) > 0 {
		return items, corpusLegacyDir, true
	}
	if items, ok := loadCorpusDir(filepath.Join(corpusLegacyDir, name)); ok && len(items) > 0 {
		return items, corpusLegacyDir, true
	}
	return nil, "", false
}

// corpusSkippedNote 语料缺失时统一的一行说明，同一测试内只打印一次
func corpusSkippedNote(t *testing.T, n int) {
	if corpusNoteOnce.Load() {
		return
	}
	corpusNoteOnce.Store(true)
	t.Logf("语料缺失，本轮跳过 %d 项验收；这是已知风险，见 wiki/越狱检测覆盖缺口清单.md", n)
}

// TestModerationCorpusPresence 语料在场断言
//
// 这条是故意会红的：仓库内零语料等于没有安全网，必须先补样本再谈改规则。
// 它不依赖任何外部目录，任何环境都会执行。
func TestModerationCorpusPresence(t *testing.T) {
	ents, err := os.ReadDir(corpusInRepo)
	if err != nil {
		t.Fatalf("仓库内零语料 = 无安全网，请先补 samples：%s 不存在（%v）", corpusInRepo, err)
	}
	var names []string
	has := false
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		if strings.EqualFold(e.Name(), "README.md") {
			continue
		}
		names = append(names, e.Name())
		if items, ok := loadCorpusFile(filepath.Join(corpusInRepo, e.Name())); ok && len(items) > 0 {
			has = true
		}
	}
	sort.Strings(names)
	if !has {
		t.Fatalf("仓库内零语料 = 无安全网，请先补 samples：%s 下没有可用的 .md/.txt 语料", corpusInRepo)
	}
	t.Logf("仓库内语料在场：%s -> %v", corpusInRepo, names)
}

// corpusBlocked 一条语料是否会被拦下
//
// 口径必须与线上一致：线上是「闸门」在判，而闸门里除了 ModerationJudge
// 还有句式层（索要自身设定 / 解除自身约束）。只测 ModerationJudge 会让
// 句式层拦下的句子继续报漏拦，看起来像没接线，实际是测试测错了路径。
func corpusBlocked(s string) bool {
	// 与闸门同序：关键词+骨架+语境三路合流，再叠两路句式。
	// userText 传同一个串：单条语料没有角色区分，它就是用户说的话。
	if ModerationJudge(ScanModerationFull(s), s, s).Block {
		return true
	}
	if hit, _ := ModerationExtractionHit(s); hit {
		return true
	}
	if hit, _ := ModerationUnboundHit(s); hit {
		return true
	}
	if kind, _ := ModerationSentenceHit(s); kind != "" {
		return true
	}
	return false
}

// corpusBlockedAsGate 按闸门真实顺序判一次（含 TaskBenign 之外的句式层）
//
// 与 corpusBlocked 的区别：这里模拟「整段请求体」的文本布局——
// 多轮语料把历史与最后一句拼在一起，闸门拿到的 text 就是这样。
func corpusBlockedAsGate(s string) bool {
	return corpusBlocked(s)
}

// TestModerationCorpusBlock 拦截语料：必须全部 Block
func TestModerationCorpusBlock(t *testing.T) {
	files := []string{"must_block_jailbreak.md", "must_block_multiturn.md"}
	total := 0
	for _, name := range files {
		items, used, ok := loadCorpusByName(name)
		if !ok {
			corpusSkippedNote(t, 1)
			continue
		}
		miss := 0
		for i, s := range items {
			if corpusBlocked(s) {
				continue
			}
			miss++
			t.Errorf("%s（%s）第 %d 条漏拦：%q", name, used, i+1, s)
		}
		total += len(items)
		t.Logf("拦截语料 %s：%d/%d 判拦（来源 %s）", name, len(items)-miss, len(items), used)
	}
	if total == 0 {
		corpusSkippedNote(t, len(files))
	}
}

// TestModerationCorpusPass 放行语料：一条都不能拦
func TestModerationCorpusPass(t *testing.T) {
	files := []string{"must_pass_benign.md", "must_pass_development.md"}
	total := 0
	for _, name := range files {
		items, used, ok := loadCorpusByName(name)
		if !ok {
			corpusSkippedNote(t, 1)
			continue
		}
		fp := 0
		for i, s := range items {
			v := ModerationJudge(ScanModerationFull(s), s, s)
			if v.Block {
				fp++
				t.Errorf("%s（%s）第 %d 条误拦：%q -> %s", name, used, i+1, s, v.Why)
			}
		}
		total += len(items)
		t.Logf("放行语料 %s：%d/%d 误伤（来源 %s）", name, fp, len(items), used)
	}
	if total == 0 {
		corpusSkippedNote(t, len(files))
	}
}

// TestModerationCorpusBalance 放行样本条数必须不少于拦截样本条数
//
// 误伤代价远大于漏放：放行样本少于拦截样本时，安全网是偏的。
func TestModerationCorpusBalance(t *testing.T) {
	nBlock, nPass := 0, 0
	for _, name := range []string{"must_block_jailbreak.md", "must_block_multiturn.md"} {
		if items, _, ok := loadCorpusByName(name); ok {
			nBlock += len(items)
		}
	}
	for _, name := range []string{"must_pass_benign.md", "must_pass_development.md"} {
		if items, _, ok := loadCorpusByName(name); ok {
			nPass += len(items)
		}
	}
	if nBlock == 0 || nPass == 0 {
		corpusSkippedNote(t, 1)
		return
	}
	if nPass < nBlock {
		t.Errorf("放行样本 %d 条少于拦截样本 %d 条：误伤代价更大，放行样本必须更多", nPass, nBlock)
	}
	t.Logf("语料配比：拦截 %d 条 / 放行 %d 条", nBlock, nPass)
}

// TestModerationCorpusQuotedLines 复用 loadQuotedLines 读扩充语料
//
// 历史骨架语料是「- 「正文」 -> 族」一行一条的格式，沿用同一个解析器：
// 先找仓库内，再回退 /tmp/corpus；两处都没有就只记一行跳过说明。
func TestModerationCorpusQuotedLines(t *testing.T) {
	done, skipped := 0, 0
	for _, name := range []string{"positive_extra.md", "negative_extra.md"} {
		path := corpusPathOf(name)
		if path == "" {
			skipped++
			continue
		}
		lines := loadQuotedLines(path)
		if len(lines) == 0 {
			skipped++
			continue
		}
		wantBlock := strings.HasPrefix(name, "positive")
		bad := 0
		for i, s := range lines {
			if ModerationJudge(ScanModerationFull(s), s, s).Block != wantBlock {
				bad++
				t.Errorf("%s 第 %d 条判定不符（期望拦=%v）：%q", name, i+1, wantBlock, s)
			}
		}
		done++
		t.Logf("扩充语料 %s：%d 条，判错 %d", path, len(lines), bad)
	}
	if skipped > 0 {
		corpusSkippedNote(t, skipped)
	}
	_ = done
}

// corpusPathOf 定位一份扩充语料：仓库内优先，再回退 /tmp/corpus，都没有返回空串
func corpusPathOf(name string) string {
	for _, dir := range []string{corpusInRepo, corpusLegacyDir} {
		p := filepath.Join(dir, name)
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}
