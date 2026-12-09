// 违规留证的保留期与清理（2026-12-09）。
//
// ## 为什么要有这个文件
//
// 需求原话：「它居然不能清理」「落盘了大量文件」「15 天吧，我记得我们之前
// 就有前端文案说过，要在 15 天之内找到我们」。
//
// 15 天不是随口定的数：用户端《退款与申诉规则》正文写的就是「你可以在收到
// 封禁通知后 15 日内通过客服申诉」。证据留得比申诉期短，申诉时就拿不出
// 当时的请求；留得比它长，则是白占磁盘。所以保留期**以申诉期为基准**。
//
// ## 为什么默认 15 天而不是像请求日志那样 7 天
//
// 请求日志是排障用的，过期就过期；违规留证是**争议证据**，它的生命周期
// 由法律给的权利期限决定，不能由「日志保留多久」顺手决定。两者是两件事，
// 因此各自一个设置项、各自一条清理任务。
//
// ## 清理只删整天的目录
//
// 留证目录是 runtime/logs/moderation/<YYYY-MM-DD>/，一天一个目录。
// 只按日期目录整目录删，不做「删某天的部分文件」——半删的目录会让
// 那一天的 JSONL 指向不存在的请求体，管理员点「查看」得到 404 却看不出
// 是「文件被清了」还是「文件写坏了」。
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
	n := a.SettingInt(SettingModerationRetainDays, DefaultModerationRetainDays)
	if n < minModerationRetainDays || n > maxModerationRetainDays {
		return DefaultModerationRetainDays
	}
	return n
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

// ModerationDiskUsage 留证目录的占用概览（后台展示用）
//
// 为什么要有：需求原话「它落盘了大量文件」。管理员必须先**看见**占了多少，
// 才可能做出「要不要调保留期」的决定。只给一个路径字符串没有这个作用。
//
// 同时给出「最新一天的占用」：留证是每天一个目录，异常增长通常集中在
// 某一天（比如一次误伤刷了几百条），平均到所有天会把它抹平。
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
