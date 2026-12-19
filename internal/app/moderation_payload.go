// 违规留证请求体的读取（2026-12-09）。
//
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"os"
	"path/filepath"
	"strings"
)

// moderationPayloadMax 单条留证请求体上限（8MB）
const moderationPayloadMax = 8 << 20

// moderationReadRelFile 按「日期/文件名」相对路径读回留证文件（公共实现）
//
// 2026-12-19 审查修复：原 ModerationPayloadRead 与 ModerationSentTextRead 逐行重复，
// 安全校验分叉风险；统一到这一处，调用方只传文件名校验函数与大小上限。
func (a *App) moderationReadRelFile(rel string, maxSize int64, validName func(string) bool) (string, bool) {
	rel = strings.TrimSpace(rel)
	if rel == "" || a == nil || a.Cfg == nil || a.Cfg.RuntimeDir == "" {
		return "", false
	}
	if strings.Contains(rel, "\\") {
		return "", false
	}
	rel = strings.ReplaceAll(rel, "\\", "/")
	if strings.HasPrefix(rel, "/") || strings.Contains(rel, "..") {
		return "", false
	}
	parts := strings.Split(rel, "/")
	if len(parts) != 2 {
		return "", false
	}
	day, name := parts[0], parts[1]
	if !validModerationDay(day) || !validName(name) {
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
	if err != nil || st.IsDir() || st.Size() > maxSize {
		return "", false
	}
	b, err := os.ReadFile(cleanP)
	if err != nil {
		return "", false
	}
	return string(b), true
}

// ModerationPayloadRead 读取一条违规留证的完整请求体原文
//
// rel 形如 "2026-12-09/20261209-001119-4e4eb5.req.json"。
// 返回 (原文, 是否成功)；任何不合法路径或读盘失败都返回 false。
func (a *App) ModerationPayloadRead(rel string) (string, bool) {
	return a.moderationReadRelFile(rel, moderationPayloadMax, validModerationReqName)
}

// validModerationDay 目录名必须是 YYYY-MM-DD
func validModerationDay(s string) bool {
	if len(s) != 10 {
		return false
	}
	for i, c := range s {
		if i == 4 || i == 7 {
			if c != '-' {
				return false
			}
			continue
		}
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// validModerationReqName 文件名只允许字母数字 . _ -，且以 .req.json 结尾
func validModerationReqName(s string) bool {
	if !strings.HasSuffix(s, ".req.json") || len(s) > 120 {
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
