// 违规留证请求体的读取（2026-12-09）。
//
// 后台「违规记录」原来只显示一个 payload_file 路径，管理员要判断
// 「是误伤还是真违规」只能 SSH 上去翻文件。这里提供按相对路径读取的能力，
// 供 moderation_record 路由返回给前端做「对话视图」。
//
// ## 安全边界（本文件唯一重要的事）
//
// 路径完全来自前端（记录里的 payload_file），必须当成不可信输入：
//   - 只允许 "<YYYY-MM-DD>/<文件名>.req.json" 两段
//   - 禁止 .. / 绝对路径 / 反斜杠 / 额外目录层级
//   - 落到磁盘前再 Clean 一次并确认仍在 ModerationRoot 下
//   - 单文件上限 8MB，避免被拿来当任意大文件读取器
//
// 只读、只返回原文，不做任何解析（解析交给前端/调用方）。
package app

import (
	"os"
	"path/filepath"
	"strings"
)

// moderationPayloadMax 单条留证请求体上限（8MB）
const moderationPayloadMax = 8 << 20

// ModerationPayloadRead 读取一条违规留证的完整请求体原文
//
// rel 形如 "2026-12-09/20261209-001119-4e4eb5.req.json"。
// 返回 (原文, 是否成功)；任何不合法路径或读盘失败都返回 false。
func (a *App) ModerationPayloadRead(rel string) (string, bool) {
	rel = strings.TrimSpace(rel)
	if rel == "" || a == nil || a.Cfg == nil || a.Cfg.RuntimeDir == "" {
		return "", false
	}
	// 统一成 / 再按段校验：Windows 反斜杠与多余 / 一律拒绝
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
	if !validModerationDay(day) || !validModerationReqName(name) {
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
	if err != nil || st.IsDir() || st.Size() > moderationPayloadMax {
		return "", false
	}
	b, err := os.ReadFile(cleanP)
	if err != nil {
		return "", false
	}
	return string(b), true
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
