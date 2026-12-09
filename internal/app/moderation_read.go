// 违规留证的读取与统计（2026-12-09）。
//
// 从 moderation_enforce.go 拆出：那边是「命中之后写什么」（落盘、文案、封禁），
// 这边是「后台怎么读回来」（列表、统计、磁盘占用）。两者共享 ModerationRecord
// 这一个类型，但变更理由完全不同——加一条落盘字段与改一次后台口径是两件事。
// 拆之前 enforce 已到 245 行，越过 240 行死线。
package app

import (
	"os"
	"path/filepath"
)

// ModerationLogTail 读最近 N 条违规记录（后台展示用）
//
// 从最近几天的文件倒着读，凑够 limit 条就停。不整目录扫全量：
// 违规记录本应极少，但真出问题时可能一天上千条，全读会把内存吃满。
func (a *App) ModerationLogTail(limit int) []ModerationRecord {
	out := []ModerationRecord{}
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	root := a.ModerationRoot()
	// 目录名是日期，字典序即时间序；倒序取最近的。
	// 复用 moderationDayDirs：它已按 validModerationDay 过滤，
	// 两处各写一份「哪些目录算一天」的判据，迟早会在脏目录上分叉。
	names := a.moderationDayDirs()
	for i := len(names) - 1; i >= 0 && len(out) < limit; i-- {
		path := filepath.Join(root, names[i], names[i]+".jsonl")
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		// 解析复用 ModerationParseRecords（moderation_records.go）：
		// 两处各写一份 JSON 解析，迟早会在「半行怎么办」上分叉。
		day := ModerationParseRecords(string(raw))
		for j := len(day) - 1; j >= 0 && len(out) < limit; j-- {
			out = append(out, day[j])
		}
	}
	return out
}

// ModerationStats 违规记录概览（后台卡片）
//
// ## 为什么只有 blocked 一个口径（2026-12-09 改）
//
// 旧实现数「拦截」与「仅可疑」两个数。但可疑档已经不再记录
// （见 moderation_gate.go 的说明：判不了的不记，也不出现在后台），
// 所以这里只剩「拦了多少次」。
//
// 历史上落盘过的可疑记录仍在文件里，统计时一并跳过——后台只呈现
// 确凿拦截，翻旧账不该把废纸又翻出来。
func (a *App) ModerationStats() map[string]any {
	recent := a.ModerationLogTail(1000)
	blocked := 0
	for _, r := range recent {
		if r.Blocked {
			blocked++
		}
	}
	return map[string]any{
		"count":   blocked,
		"blocked": blocked,
		"dir":     a.ModerationRoot(),
	}
}
