// 违规留证的保留期与清理（2026-12-09）。
// 默认 15 天以《退款与申诉规则》的 15 日申诉期为基准；按日期目录整目录删。
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// SettingModerationRetainDays 违规留证保留天数
const SettingModerationRetainDays = "moderation_retain_days"

// DefaultModerationRetainDays 默认保留天数
//
// 15 = 用户端申诉期（见文件头）。改这个数必须同步改用户端申诉规则正文，
// 否则会出现「规则说 15 天内可申诉，但第 10 天证据已经没了」。
const DefaultModerationRetainDays = 15

// 保留期上下限
//
// 下限 1 天与请求日志同口径：0 或负数语义上是「立刻全删」，那是危险操作，
// 不该由「填了个 0」意外触发。上限 3650 天防止填成极大值后「看似开启、
// 实则永不清理」。
const (
	minModerationRetainDays = 1
	maxModerationRetainDays = 3650
)

// MinModerationRetainDays 保留期下限（供管理端返回给前端渲染 min）
func MinModerationRetainDays() int { return minModerationRetainDays }

// MaxModerationRetainDays 保留期上限
func MaxModerationRetainDays() int { return maxModerationRetainDays }

// ModerationRetainDays 当前生效的保留天数
func (a *App) ModerationRetainDays() int {
	return a.SettingIntBounded(SettingModerationRetainDays)
}

// moderationDayDirs 列出留证根下所有「日期形态」的目录名（升序）
func (a *App) moderationDayDirs() []string {
	entries, err := os.ReadDir(a.ModerationRoot())
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if validModerationDay(e.Name()) {
			out = append(out, e.Name())
		}
	}
	return out
}

// ModerationPurgeBefore 删除 day 之前（不含 day）的所有留证目录，返回删除的文件数
//
// 只删严格早于 day 的目录：保留期是「最近 N 天」，第 N 天当天仍要保留。
func (a *App) ModerationPurgeBefore(day string) int {
	root := a.ModerationRoot()
	removed := 0
	for _, name := range a.moderationDayDirs() {
		if name >= day {
			continue
		}
		dir := filepath.Join(root, name)
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			if os.Remove(filepath.Join(dir, e.Name())) == nil {
				removed++
			}
		}
		// 目录删不掉（有别的进程刚写进来）不算失败：下次清理会再试。
		_ = os.Remove(dir)
	}
	return removed
}

// PurgeExpiredModeration 按当前保留期清理过期留证，返回删除的文件数
func (a *App) PurgeExpiredModeration() int {
	if a == nil || a.Cfg == nil || a.Cfg.RuntimeDir == "" {
		return 0
	}
	days := a.ModerationRetainDays()
	cutoff := a.Now().AddDate(0, 0, -days).Format("2006-01-02")
	n := a.ModerationPurgeBefore(cutoff)
	if n > 0 {
		log.Printf("违规留证过期清理：删除 %d 个文件（保留 %d 天，早于 %s）", n, days, cutoff)
	}
	return n
}

// ModerationDiskUsage 留证目录的占用概览（后台展示用）：总量 + 最新一天占用。
func (a *App) ModerationDiskUsage() map[string]any {
	root := a.ModerationRoot()
	dirs := a.moderationDayDirs()
	var total int64
	files := 0
	lastDay, lastSize, lastFiles := "", int64(0), 0
	for _, name := range dirs {
		size, n := dirSize(filepath.Join(root, name))
		total += size
		files += n
		if name > lastDay {
			lastDay, lastSize, lastFiles = name, size, n
		}
	}
	return map[string]any{
		"dir":            root,
		"days":           len(dirs),
		"files":          files,
		"bytes":          total,
		"latest_day":     lastDay,
		"latest_bytes":   lastSize,
		"latest_files":   lastFiles,
		"retain_days":    a.ModerationRetainDays(),
		"default_days":   DefaultModerationRetainDays,
		"min_days":       minModerationRetainDays,
		"max_days":       maxModerationRetainDays,
		"earliest_day":   firstOr(dirs),
	}
}

// firstOr 取切片首元素，空切片返回空串
func firstOr(list []string) string {
	if len(list) == 0 {
		return ""
	}
	return list[0]
}

// dirSize 目录内文件的字节数与个数（不递归：留证目录是扁平的）
func dirSize(dir string) (int64, int) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, 0
	}
	var size int64
	n := 0
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		size += info.Size()
		n++
	}
	return size, n
}

// moderationSessionPayloads 某一天里「会话 → 该会话所有请求体文件」的映射
//
// 只读 JSONL 里的 payload_file 字段，不 stat 文件：调用方要的是「哪些路径
// 属于这个会话」，大小由调用方自己按需 stat。
func (a *App) moderationSessionPayloads(day string) map[string][]string {
	out := map[string][]string{}
	raw, err := os.ReadFile(filepath.Join(a.ModerationRoot(), day, day+".jsonl"))
	if err != nil {
		return out
	}
	for _, r := range ModerationParseRecords(string(raw)) {
		if r.PayloadFile == "" {
			continue
		}
		s := r.Session
		if s == "" {
			// 旧记录没有会话字段：用 payload_file 自身当键，等于「每条独立」，
			// 既不误删别人的文件，也保持旧行为。
			s = "file:" + r.PayloadFile
		}
		out[s] = append(out[s], r.PayloadFile)
	}
	return out
}

// moderationDayOf 从相对路径里取日期段（"2026-12-09/x.req.json" → "2026-12-09"）
func moderationDayOf(rel string) string {
	if i := strings.IndexByte(rel, '/'); i > 0 {
		return rel[:i]
	}
	return ""
}

// moderationPayloadSize 请求体文件大小（不存在返回 0）
func (a *App) moderationPayloadSize(rel string) int64 {
	p := filepath.Join(a.ModerationRoot(), filepath.FromSlash(rel))
	st, err := os.Stat(p)
	if err != nil || st.IsDir() {
		return 0
	}
	return st.Size()
}

// 让 time 包被引用（PurgeExpiredModeration 用 a.Now() 返回 time.Time）
var _ = time.Now
