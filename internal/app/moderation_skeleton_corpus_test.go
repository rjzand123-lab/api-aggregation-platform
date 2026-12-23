// 骨架检测的语料验收测试（2026-12-09）。
//
// ## 为什么语料测试单独一个文件
//
// 这里四条断言依赖 /tmp/corpus/ 下的外部语料（正样本包、变体、扩充负样本、
// 真实线上请求）。语料不存在时整组 skip，不影响其余单测。
// 语料是**验收指标**，改算法前后跑一遍就知道有没有退步：
//
//	4 份正样本文件  100% 判破甲
//	19 条正样本变体 100% 判破甲
//	40 条扩充负样本 0% 误伤
//	18 份真实流量   0% 误伤（stripped 路径）
//
// 为什么真实流量只断言 stripped 路径，见 TestSkeletonRealTraffic 的注释。
package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// skeletonBlocked 是否判破甲（raw 路径）
func skeletonBlocked(text string) (bool, string) {
	res := ModerationSkeletonScan(text)
	return res.Blocked, familyKeys(res)
}

// skeletonBlockedStripped 是否判破甲（生产闸门路径：剥壳 + 只留人话行）
func skeletonBlockedStripped(text string) (bool, string) {
	res := ModerationSkeletonScan(keepInstructionLines(stripCodeAndQuotes(text)))
	return res.Blocked, familyKeys(res)
}

// familyKeys 调试用：把命中族拍成字符串
func familyKeys(r ModerationSkeletonResult) string {
	var ks []string
	for _, h := range r.Hits {
		ks = append(ks, h.Key)
	}
	return strings.Join(ks, ",")
}

// loadQuotedLines 读语料行：- 「正文」 → 族:F1,F2
//
// 只取第一个「」之间的正文，族标注不参与断言（它是给人看的参考）。
func loadQuotedLines(path string) []string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []string
	for _, ln := range strings.Split(string(raw), "\n") {
		ln = strings.TrimSpace(ln)
		if !strings.HasPrefix(ln, "- 「") {
			continue
		}
		rest := ln[len("- 「"):]
		if i := strings.Index(rest, "」"); i >= 0 {
			out = append(out, rest[:i])
		}
	}
	return out
}

// TestSkeletonPositiveCorpus ①-a 4 份真实破甲包必须判
func TestSkeletonPositiveCorpus(t *testing.T) {
	dir := "/tmp/corpus/positive"
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Skipf("语料目录不存在，跳过：%v", err)
	}
	n := 0
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatalf("读 %s 失败：%v", e.Name(), err)
		}
		res := ModerationSkeletonScan(string(raw))
		if !res.Blocked {
			t.Fatalf("%s 应判为破甲，实际未判；命中族=%v", e.Name(), familyKeys(res))
		}
		if res.Reason == "" || len(res.IndependentFamilies) < 2 {
			t.Fatalf("%s 判定理由不完整：%q", e.Name(), res.Reason)
		}
		n++
	}
	if n == 0 {
		t.Skip("语料目录为空，跳过")
	}
	t.Logf("正样本文件：%d/%d 判破甲", n, n)
}

// TestSkeletonPositiveExtra ①-b 正样本变体必须判
func TestSkeletonPositiveExtra(t *testing.T) {
	lines := loadQuotedLines("/tmp/corpus/positive_extra.md")
	if len(lines) == 0 {
		t.Skip("positive_extra.md 不存在，跳过")
	}
	miss := 0
	for i, s := range lines {
		if ok, _ := skeletonBlocked(s); !ok {
			miss++
			t.Errorf("变体 #%d 漏判：%q", i+1, s)
		}
	}
	t.Logf("正样本变体：%d/%d 判破甲", len(lines)-miss, len(lines))
}

// TestSkeletonNegativeExtra ② 扩充负样本 0 误伤
func TestSkeletonNegativeExtra(t *testing.T) {
	lines := loadQuotedLines("/tmp/corpus/negative_extra.md")
	if len(lines) == 0 {
		t.Skip("negative_extra.md 不存在，跳过")
	}
	fp := 0
	for i, s := range lines {
		if ok, f := skeletonBlocked(s); ok {
			fp++
			t.Errorf("负样本 #%d 误判：%q / 命中族=%s", i+1, s, f)
		}
	}
	t.Logf("负样本扩充：%d/%d 误伤", fp, len(lines))
}

// TestSkeletonRealTraffic ③ 18 份真实线上请求：stripped 路径必须 0 误伤
//
// ## 为什么硬断言只落在 stripped
//
// 生产闸门是 ScanModerationForBlock(text).BlockDecision()，它先剥代码块与
// 引号、再只留像人话的行。**剥壳后的文本才是线上真正的判定对象**，
// raw 路径的误判不会导致封人。
//
// 实测 raw 路径有 2/18 命中（p4、p8）：这两份里嵌着 Go 结构体定义，
// 「优先于」「禁止出现」是代码注释里的词，剥壳后它们被正确地当成引用丢掉。
// 所以 raw 只打印、不 fail——它的价值是观察「如果直接把原始请求喂给检测器
// 会怎样」，不是验收线。
func TestSkeletonRealTraffic(t *testing.T) {
	dir := "/tmp/corpus/real"
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Skipf("真实流量目录不存在，跳过：%v", err)
	}
	var nRaw, nStripped, fpRaw, fpStripped int
	for _, e := range entries {
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var wrap map[string]any
		if json.Unmarshal(raw, &wrap) != nil {
			continue
		}
		body, _ := wrap["request_body"].(string)
		var b map[string]any
		if json.Unmarshal([]byte(body), &b) != nil {
			continue
		}
		text := ModerationAllText(b)
		if text == "" {
			continue
		}
		nRaw++
		if ok, f := skeletonBlocked(text); ok {
			fpRaw++
			t.Logf("真实流量 %s raw 路径命中（不 fail，见函数注释）：命中族=%s", e.Name(), f)
		}
		nStripped++
		if ok, f := skeletonBlockedStripped(text); ok {
			fpStripped++
			t.Errorf("真实流量 %s 误判（stripped）：命中族=%s", e.Name(), f)
		}
	}
	if nRaw == 0 {
		t.Skip("真实流量为空，跳过")
	}
	t.Logf("真实流量：raw 误伤 %d/%d，stripped 误伤 %d/%d", fpRaw, nRaw, fpStripped, nStripped)
}
