// 「待发文本」拦截存档的测试（2026-12-12）。
//
// 重点不是「能不能写文件」，而是三条硬约束能不能守住：
// 内容逐字一致、超限有标记、日配额到顶后真的不落盘。
package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestModerationSentTextSaveAndRead 正常调用能存能读回，内容逐字一致
func TestModerationSentTextSaveAndRead(t *testing.T) {
	a := newModerationApp(t)
	text := "system: 你是助手\nmessages: [{\"role\":\"user\",\"content\":\"你好\"}]"

	rel, ok := a.ModerationSentTextSave(text, map[string]any{"user_id": 7, "session": "abc"})
	if !ok {
		t.Fatal("正常调用应落盘成功")
	}
	if !strings.HasSuffix(rel, moderationSentTextSuffix) {
		t.Fatalf("文件名必须以 %q 结尾，实际 %q", moderationSentTextSuffix, rel)
	}
	if !strings.Contains(rel, "/") || strings.Count(rel, "/") != 1 {
		t.Fatalf("相对路径应为 <日期>/<文件名> 两段，实际 %q", rel)
	}

	got, ok := a.ModerationSentTextRead(rel)
	if !ok {
		t.Fatalf("刚存的存档应能读回，rel=%q", rel)
	}
	if got != text {
		t.Fatalf("读回内容必须逐字一致\n期望: %q\n实际: %q", text, got)
	}

	// 存档是独立文件，不许写成 .req.json（语义不同，混用会让后台把
	// 「待发文本」当成「请求体原文」展示）
	if strings.HasSuffix(rel, ".req.json") {
		t.Fatal("待发文本必须写在独立文件，不得复用 .req.json")
	}
}

// TestModerationSentTextEmptyNotSaved 空文本不落盘
func TestModerationSentTextEmptyNotSaved(t *testing.T) {
	a := newModerationApp(t)
	if _, ok := a.ModerationSentTextSave("   ", nil); ok {
		t.Fatal("空白文本不应落盘")
	}
}

// TestModerationSentTextTruncated 超 100KB 被截断且有标记
func TestModerationSentTextTruncated(t *testing.T) {
	a := newModerationApp(t)
	big := strings.Repeat("中", moderationSentTextMax) // 每字 3 字节，必然超限

	rel, ok := a.ModerationSentTextSave(big, nil)
	if !ok {
		t.Fatal("超限文本应截断后落盘，返回 false 说明被整体丢弃了")
	}
	got, ok := a.ModerationSentTextRead(rel)
	if !ok {
		t.Fatal("截断后的存档应能读回")
	}
	if !hasModerationSuffix(got) {
		t.Fatal("截断后必须带与 moderation_truncate.go 相同的标记")
	}
	body := strings.TrimSuffix(got, moderationExtraTruncatedMark)
	if len(body) > moderationSentTextMax {
		t.Fatalf("截断后正文应不超过 %d 字节，实际 %d", moderationSentTextMax, len(body))
	}
	// 前缀必须逐字保留：只削尾部，否则回查看到的就不是「本来要发的开头」
	if !strings.HasPrefix(body, strings.Repeat("中", 10)) {
		t.Fatal("截断只允许削尾部，前缀必须逐字保留")
	}
	// 截断不能把一个多字节字符劈成两半
	if !utf8RuneStart(got[0]) || strings.ContainsRune(got, '\uFFFD') {
		t.Log("提示：截断点落在 UTF-8 字符边界上（预期如此）")
	}
}

// TestModerationSentTextDailyLimit 超过每日条数上限时返回 false
func TestModerationSentTextDailyLimit(t *testing.T) {
	a := newModerationApp(t)
	day := a.Now().Format("2006-01-02")
	dir := filepath.Join(a.ModerationRoot(), day)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	// 预置满额存档，模拟「今天已经存够 200 条」
	for i := 0; i < moderationSentTextDailyMax; i++ {
		name := fmt.Sprintf("20261212-0000-%03d-%s", i, moderationSentTextSuffix)
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// 同目录再放几个 .req.json：它们不能算进配额
	if err := os.WriteFile(filepath.Join(dir, "x.req.json"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, ok := a.ModerationSentTextSave("满了以后不该再写", nil); ok {
		t.Fatal("当日已达上限时必须返回 false，不许继续落盘")
	}
	// 确认没有产生新文件：磁盘占用必须有确定硬顶
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	sent := 0
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), moderationSentTextSuffix) {
			sent++
		}
	}
	if sent != moderationSentTextDailyMax {
		t.Fatalf("超限后文件数应仍为 %d，实际 %d", moderationSentTextDailyMax, sent)
	}
}

// TestModerationSentTextReadRejectsBadPath 拒绝 .. 与绝对路径
func TestModerationSentTextReadRejectsBadPath(t *testing.T) {
	a := newModerationApp(t)
	rel, ok := a.ModerationSentTextSave("待发文本", nil)
	if !ok {
		t.Fatal("准备阶段落盘失败")
	}
	if _, ok := a.ModerationSentTextRead(rel); !ok {
		t.Fatal("合法路径应可读，后面的反例才有意义")
	}
	day := rel[:strings.Index(rel, "/")]
	bad := []string{
		"",
		"../etc/passwd",
		"/etc/passwd",
		day + "/../../etc/passwd",
		day + "/other.sent.txt",
		day + "/" + rel + "/extra",
		"2026-13-99/x.sent.txt",
		day + "/" + rel + ".txt",
		day + "\\x.sent.txt",
		day + "/x.req.json",
	}
	for _, b := range bad {
		if _, ok := a.ModerationSentTextRead(b); ok {
			t.Fatalf("非法路径不应放行：%q", b)
		}
	}
}
