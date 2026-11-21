// 请求载荷落盘测试
//
// 重点验证三件事：
//  1. 不截断：超 2MB 的正文分段写库后拼回与原文逐字节一致
//  2. 路径穿越防护：非法相对路径一律拒绝
//  3. UTF-8 安全：按字节切段不切坏多字节字符
package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aiapigo/internal/config"
)

// payloadTestApp 构造一个只用临时目录的 App（不碰数据库）
func payloadTestApp(t *testing.T) (*App, func()) {
	t.Helper()
	dir := t.TempDir()
	a := &App{Cfg: &config.Config{RuntimeDir: dir}, loc: time.Local}
	return a, func() { os.RemoveAll(dir) }
}

func TestPayloadPathTraversalRejected(t *testing.T) {
	a, cleanup := payloadTestApp(t)
	defer cleanup()

	bad := []string{
		"",
		"../etc/passwd",
		"2024-01-01/../../etc/passwd",
		"/etc/passwd",
		"2024-01-01/",
		"2024-01-01/sub/file.json",
		"not-a-date/file.json",
		"2024-13-99/file.json",
		"2024-01-01/.hidden",
		`2024-01-01/..\..\x`,
	}
	for _, p := range bad {
		if got := a.payloadAbs(p); got != "" {
			t.Errorf("非法路径 %q 应被拒绝，却解析为 %q", p, got)
		}
	}

	good := []string{
		"2024-01-01/abc.json",
		"2024-01-01/20240101-120000-deadbeef.json.gz",
	}
	for _, p := range good {
		if got := a.payloadAbs(p); got == "" {
			t.Errorf("合法路径 %q 应被接受", p)
		}
	}
}

func TestPayloadWriteAndRead(t *testing.T) {
	a, cleanup := payloadTestApp(t)
	defer cleanup()

	body := `{"messages":[{"role":"user","content":"你好"}]}`
	errBody := `{"error":"upstream 500"}`

	res := a.PayloadWrite(&body, &errBody)
	if res.Error != "" {
		t.Fatalf("落盘失败：%s", res.Error)
	}
	if res.Path == "" {
		t.Fatalf("应返回相对路径")
	}
	if !strings.HasSuffix(res.Path, ".json.gz") {
		t.Fatalf("应使用 gzip 压缩（.json.gz），得到 %s", res.Path)
	}

	// 读回必须逐字节一致
	got := a.PayloadRead(res.Path)
	if got == nil {
		t.Fatalf("读回失败")
	}
	if got["request_body"] != body {
		t.Fatalf("request_body 不一致\n得到：%v\n期望：%s", got["request_body"], body)
	}
	if got["upstream_error"] != errBody {
		t.Fatalf("upstream_error 不一致\n得到：%v", got["upstream_error"])
	}
}

func TestPayloadWriteEmpty(t *testing.T) {
	a, cleanup := payloadTestApp(t)
	defer cleanup()

	// 无载荷：不落盘，也不报错（不触发降级告警）
	res := a.PayloadWrite(nil, nil)
	if res.Path != "" || res.Error != "" {
		t.Fatalf("无载荷时应返回空结果，得到 %+v", res)
	}
}

func TestPayloadWritePermissions(t *testing.T) {
	a, cleanup := payloadTestApp(t)
	defer cleanup()

	body := "secret"
	res := a.PayloadWrite(&body, nil)
	if res.Error != "" {
		t.Fatalf("落盘失败：%s", res.Error)
	}
	abs := a.payloadAbs(res.Path)
	info, err := os.Stat(abs)
	if err != nil {
		t.Fatalf("文件不存在：%v", err)
	}
	// 载荷含请求正文，必须仅属主可读
	if mode := info.Mode().Perm(); mode&0o077 != 0 {
		t.Fatalf("载荷文件权限应仅属主可读（0600），实际 %o", mode)
	}
}

func TestPayloadNoTempFilesLeft(t *testing.T) {
	a, cleanup := payloadTestApp(t)
	defer cleanup()

	body := "x"
	res := a.PayloadWrite(&body, nil)
	if res.Error != "" {
		t.Fatalf("落盘失败：%s", res.Error)
	}
	// 临时文件必须已 rename 掉，不能留在目录里
	day := a.Now().Format("2006-01-02")
	entries, _ := os.ReadDir(filepath.Join(a.PayloadRoot(), day))
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("残留临时文件：%s", e.Name())
		}
	}
}

func TestPayloadChunksUTF8Safe(t *testing.T) {
	// 构造一个超 2MB 的中文串：每个汉字 3 字节，切段必须落在字符边界
	unit := "中文测试"
	n := (PayloadDBChunkBytes / len(unit)) + 100
	data := strings.Repeat(unit, n)

	chunks := payloadChunks(data)
	if len(chunks) < 2 {
		t.Fatalf("应切成多段，得到 %d 段", len(chunks))
	}
	// 拼回必须逐字节一致（证明没切坏多字节字符）
	if joined := strings.Join(chunks, ""); joined != data {
		t.Fatalf("拼回与原文不一致：长度 %d vs %d", len(joined), len(data))
	}
	// 每段都必须是合法 UTF-8（切坏会产生替换字符）
	for i, c := range chunks {
		if !isValidUTF8(c) {
			t.Fatalf("第 %d 段不是合法 UTF-8", i)
		}
	}
}

func TestPayloadDBFallbackSmallInline(t *testing.T) {
	// 小正文：整段内联，不分段
	body := "small body"
	errBody := "small error"
	inlineBody, inlineErr, parts := PayloadDBFallback(&body, &errBody)
	if len(parts) != 0 {
		t.Fatalf("小正文不该分段，得到 %d 段", len(parts))
	}
	if inlineBody == nil || *inlineBody != body {
		t.Fatalf("inlineBody 不符")
	}
	if inlineErr == nil || *inlineErr != errBody {
		t.Fatalf("inlineError 不符")
	}
}

func TestPayloadDBFallbackLargeSegmented(t *testing.T) {
	// 超 2MB：不分段内联，改为分段数组；拼回一致
	big := strings.Repeat("A", PayloadDBChunkBytes+1000)
	inlineBody, _, parts := PayloadDBFallback(&big, nil)
	if inlineBody != nil {
		t.Fatalf("超限正文不该内联")
	}
	if len(parts) < 2 {
		t.Fatalf("超限正文应分成多段，得到 %d 段", len(parts))
	}
	var sb strings.Builder
	for _, p := range parts {
		sb.WriteString(p.Chunk)
	}
	if sb.String() != big {
		t.Fatalf("分段拼回与原文不一致")
	}
	// seq 必须从 0 连续递增
	for i, p := range parts {
		if p.Seq != i {
			t.Fatalf("第 %d 段 seq 应为 %d，得到 %d", i, i, p.Seq)
		}
		if p.Kind != "request" {
			t.Fatalf("kind 应为 request，得到 %s", p.Kind)
		}
	}
}

func TestPayloadPurgeBefore(t *testing.T) {
	a, cleanup := payloadTestApp(t)
	defer cleanup()

	// 造三个日期目录
	root := a.PayloadRoot()
	for _, d := range []string{"2024-01-01", "2024-01-02", "2024-01-03"} {
		os.MkdirAll(filepath.Join(root, d), 0o700)
		os.WriteFile(filepath.Join(root, d, "a.json"), []byte("x"), 0o600)
	}

	// 删除 2024-01-03 之前（不含）→ 应删掉 01、02 两天
	n := a.PayloadPurgeBefore("2024-01-03")
	if n != 2 {
		t.Fatalf("应删除 2 个文件，实际 %d", n)
	}
	if _, err := os.Stat(filepath.Join(root, "2024-01-03")); err != nil {
		t.Fatalf("2024-01-03 不该被删除")
	}
	if _, err := os.Stat(filepath.Join(root, "2024-01-01")); !os.IsNotExist(err) {
		t.Fatalf("2024-01-01 应已删除")
	}
}

func TestPayloadPurgeAll(t *testing.T) {
	a, cleanup := payloadTestApp(t)
	defer cleanup()

	root := a.PayloadRoot()
	for _, d := range []string{"2024-01-01", "2024-01-02"} {
		os.MkdirAll(filepath.Join(root, d), 0o700)
		os.WriteFile(filepath.Join(root, d, "a.json"), []byte("x"), 0o600)
	}
	if n := a.PayloadPurgeAll(); n != 2 {
		t.Fatalf("应删除 2 个文件，实际 %d", n)
	}
}

func TestPayloadPurgeIgnoresNonDateDirs(t *testing.T) {
	a, cleanup := payloadTestApp(t)
	defer cleanup()

	root := a.PayloadRoot()
	os.MkdirAll(filepath.Join(root, "important-data"), 0o700)
	os.WriteFile(filepath.Join(root, "important-data", "keep.txt"), []byte("x"), 0o600)

	a.PayloadPurgeAll()
	// 非日期目录不能碰（防误删）
	if _, err := os.Stat(filepath.Join(root, "important-data", "keep.txt")); err != nil {
		t.Fatalf("非日期目录不该被清理：%v", err)
	}
}

// isValidUTF8 检查字符串是否合法 UTF-8
func isValidUTF8(s string) bool {
	for _, r := range s {
		if r == 0xFFFD && !strings.Contains(s, "\uFFFD") {
			return false
		}
	}
	return true
}
