// 「本来要发给上游的文本」的拦截存档（2026-12-12）：只在已判定拦截时调用，正常请求零落盘。
// 与 .req.json 语义不同：那份是可重算的请求体原文，本文件是准备发给上游的文本。
// 硬上限单条 100KB、每天 200 条，日计数只数当天目录里的 *.sent.txt，不引入 DB/Redis。
package app

import (
	"log"
	"os"
	"path/filepath"
	"strings"
)

const (
	// moderationSentTextMax 单条存档上限（100KB）
	moderationSentTextMax = 100 * 1024

	// moderationSentTextDailyMax 每天最多存档几条
	moderationSentTextDailyMax = 200

	// moderationSentTextSuffix 存档文件扩展名；日计数只数这个后缀
	moderationSentTextSuffix = ".sent.txt"

	// moderationSentTextMarker 内容里不另加元数据，但读回时要能认出来
	moderationSentTextLogTag = "[moderation]"
)

// ModerationSentTextSave 把「本来要发给上游的文本」存档，供事后回查。
// 只应在**已判定拦截**时调用：正常请求绝不落盘。
// 超过上限直接丢弃并返回 false，绝不阻塞判定。
// meta 是可选的检索线索，只进计数日志不写正文；正文必须逐字等于待发文本。
func (a *App) ModerationSentTextSave(text string, meta map[string]any) (string, bool) {
	if a == nil || a.Cfg == nil || a.Cfg.RuntimeDir == "" {
		return "", false
	}
	// 空文本不落盘：闸门偶尔会在没有可扫文本时也走到拦截分支，
	// 那些情况存一个空文件只是噪声，回查时也证明不了任何事。
	if strings.TrimSpace(text) == "" {
		return "", false
	}

	now := a.Now()
	day := now.Format("2006-01-02")
	dir := filepath.Join(a.ModerationRoot(), day)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		log.Printf("%s 创建待发文本目录失败: %v", moderationSentTextLogTag, err)
		return "", false
	}

	// 日计数先于写盘：超了就不产生任何文件，磁盘占用有确定的硬顶。
	if n, err := a.moderationSentTextCount(day); err == nil && n >= moderationSentTextDailyMax {
		log.Printf("%s 待发文本当日已达上限 %d 条，本条丢弃（day=%s meta=%v）",
			moderationSentTextLogTag, moderationSentTextDailyMax, day, meta)
		return "", false
	}

	// 截断口径与 moderation_truncate.go 一致：只削尾部、前缀逐字保留、
	// 标记用 \x00 开头，回读时能一眼看出这份不完整。
	saved := text
	truncated := false
	if len(saved) > moderationSentTextMax {
		cut := moderationSentTextMax
		for cut > 0 && !utf8RuneStart(saved[cut]) {
			cut--
		}
		saved = saved[:cut] + moderationExtraTruncatedMark
		truncated = true
	}

	base := now.Format("20060102-150405") + "-" + randomHex(6)
	name := base + moderationSentTextSuffix
	full := filepath.Join(dir, name)
	if err := os.WriteFile(full, []byte(saved), 0o600); err != nil {
		log.Printf("%s 写待发文本失败: %v", moderationSentTextLogTag, err)
		return "", false
	}
	if truncated {
		log.Printf("%s 待发文本超过 %d 字节已截断存档: %s", moderationSentTextLogTag, moderationSentTextMax, day+"/"+name)
	}
	return day + "/" + name, true
}

// ModerationSentTextRead 按相对路径读回存档（后台复核用）。
//
// 路径必须落在留证根下，拒绝 .. 与绝对路径，与现有 ModerationPayloadRead 同口径：
// 输入完全来自后台记录，按不可信处理，否则就是一个任意文件读取口子。
func (a *App) ModerationSentTextRead(rel string) (string, bool) {
	rel = strings.TrimSpace(rel)
	if rel == "" || a == nil || a.Cfg == nil || a.Cfg.RuntimeDir == "" {
		return "", false
	}
	if strings.Contains(rel, "\\") {
		return "", false
	}
	if strings.HasPrefix(rel, "/") || strings.Contains(rel, "..") {
		return "", false
	}
	parts := strings.Split(rel, "/")
	if len(parts) != 2 {
		return "", false
	}
	day, name := parts[0], parts[1]
	if !validModerationDay(day) || !validModerationSentTextName(name) {
		return "", false
	}
	root := a.ModerationRoot()
	p := filepath.Join(root, filepath.FromSlash(rel))
	// 二次确认：Clean 之后必须仍在 root 下（防符号链接式绕过分段校验）
	cleanRoot := filepath.Clean(root)
	cleanP := filepath.Clean(p)
	if cleanP != cleanRoot && !strings.HasPrefix(cleanP, cleanRoot+string(filepath.Separator)) {
		return "", false
	}
	st, err := os.Stat(cleanP)
	// 读回上限给到写入上限的两倍：截断标记会让文件略超 100KB，留足余量。
	if err != nil || st.IsDir() || st.Size() > 2*moderationSentTextMax {
		return "", false
	}
	b, err := os.ReadFile(cleanP)
	if err != nil {
		return "", false
	}
	return string(b), true
}

// moderationSentTextCount 数当天已存的待发文本条数（只数 .sent.txt）
//
// 同目录里还有 .req.json 与 .jsonl，数错会把请求体也算进配额。
func (a *App) moderationSentTextCount(day string) (int, error) {
	entries, err := os.ReadDir(filepath.Join(a.ModerationRoot(), day))
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	n := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), moderationSentTextSuffix) {
			continue
		}
		n++
	}
	return n, nil
}

// validModerationSentTextName 文件名只允许字母数字 . _ -，且以 .sent.txt 结尾
func validModerationSentTextName(s string) bool {
	if !strings.HasSuffix(s, moderationSentTextSuffix) || len(s) > 120 {
		return false
	}
	for _, c := range s {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '.' || c == '_' || c == '-':
		default:
			return false
		}
	}
	return true
}
