// 站内公告的模型与查询（2026-12-06）。
//
// 表结构见 migrate_announcement.go。本文件只管「读哪些、怎么排序」，
// 写操作（后台增删改）在 httpsrv/adminannouncement.go 直接走 SQL。
package app

import "strings"

// 公告级别
const (
	AnnounceLevelInfo      = "info"
	AnnounceLevelWarn      = "warn"
	AnnounceLevelImportant = "important"
)

// Announcement 一条公告
type Announcement struct {
	ID         int
	Title      string
	Content    string
	Level      string
	Enabled    int
	RequireAck int
	StartAt    string // 空 = 立即
	EndAt      string // 空 = 永久
	CreatedAt  string
}

// announceColumns 查询列清单（读与写共用，避免两处漂移）
const announceColumns = "id, title, content, level, enabled, require_ack, " +
	"start_at, end_at, created_at"

// announceFromRow 一行 map → Announcement
func announceFromRow(row map[string]any) Announcement {
	return Announcement{
		ID:         intOf(row, "id"),
		Title:      strOf(row, "title"),
		Content:    strOf(row, "content"),
		Level:      normalizeAnnounceLevel(strOf(row, "level")),
		Enabled:    intOf(row, "enabled"),
		RequireAck: intOf(row, "require_ack"),
		StartAt:    nullableStr(row, "start_at"),
		EndAt:      nullableStr(row, "end_at"),
		CreatedAt:  strOf(row, "created_at"),
	}
}

// normalizeAnnounceLevel 脏值一律按 info
//
// 不返回错误：级别只影响样式与排序，一个拼错的值不该让整条公告消失。
func normalizeAnnounceLevel(v string) string {
	switch strings.TrimSpace(v) {
	case AnnounceLevelWarn:
		return AnnounceLevelWarn
	case AnnounceLevelImportant:
		return AnnounceLevelImportant
	}
	return AnnounceLevelInfo
}

// announceLevelRank 排序权重（越大越靠前）
func announceLevelRank(level string) int {
	switch level {
	case AnnounceLevelImportant:
		return 3
	case AnnounceLevelWarn:
		return 2
	}
	return 1
}

// AnnouncementList 全部公告（后台用，含已下架与未生效的）
func (a *App) AnnouncementList() ([]Announcement, error) {
	if a.DB == nil {
		return nil, nil
	}
	rows, err := a.DB.Query("SELECT " + announceColumns +
		" FROM announcements ORDER BY id DESC")
	if err != nil {
		return nil, err
	}
	out := make([]Announcement, 0, len(rows))
	for _, row := range rows {
		out = append(out, announceFromRow(row))
	}
	return out, nil
}

// AnnouncementsActive 当前生效中的公告（用户端用）
//
// 生效条件：enabled=1 且 now 落在 [start_at, end_at] 内（NULL 视为不限）。
//
// ## 为什么时间比较放在 SQL 里而不是 Go 里
//
// 时区。数据库里存的是站内时区的时间字面值，若取回 Go 再比，
// 就要处理 location 与夏令时；交给 MySQL 的 NOW() 则与写入同源，
// 不会出现「管理员设了 20:00 生效，实际 21:00 才生效」这种差一小时。
func (a *App) AnnouncementsActive() ([]Announcement, error) {
	if a.DB == nil {
		return nil, nil
	}
	rows, err := a.DB.Query("SELECT " + announceColumns +
		" FROM announcements WHERE enabled = 1" +
		" AND (start_at IS NULL OR start_at <= NOW())" +
		" AND (end_at IS NULL OR end_at >= NOW())" +
		" ORDER BY id DESC")
	if err != nil {
		return nil, err
	}
	out := make([]Announcement, 0, len(rows))
	for _, row := range rows {
		out = append(out, announceFromRow(row))
	}
	// 按级别排序：重要的先展示。同级别保持 id 倒序（新的在前），
	// 因为 sort.Slice 不稳定，这里用插入排序的稳定性思路手动分桶。
	sortAnnouncements(out)
	return out, nil
}

// AnnouncementHistory 通知中心的历史列表（用户端铃铛用）
//
// 与 AnnouncementsActive 的区别：**不限制生效窗口**，已过期的也返回，
// 因为用户点开通知中心就是想翻看过去收到过什么。
//
// 但**仍然过滤 enabled=0**：下架意味着管理员撤回，撤回的公告不该
// 出现在用户的历史里——那等于「发出去的话收不回」，与下架的本意冲突。
//
// 排序按 id 倒序（新的在前），不分级别：历史列表是时间线，
// 用户找的是「最近有什么」，不是「哪条最重要」。
func (a *App) AnnouncementHistory() ([]Announcement, error) {
	if a.DB == nil {
		return nil, nil
	}
	rows, err := a.DB.Query("SELECT " + announceColumns +
		" FROM announcements WHERE enabled = 1 ORDER BY id DESC")
	if err != nil {
		return nil, err
	}
	out := make([]Announcement, 0, len(rows))
	for _, row := range rows {
		out = append(out, announceFromRow(row))
	}
	return out, nil
}

// sortAnnouncements 按级别分桶排序（稳定，同级别保持原有顺序）
func sortAnnouncements(list []Announcement) {
	if len(list) < 2 {
		return
	}
	buckets := make([][]Announcement, 4)
	for _, x := range list {
		r := announceLevelRank(x.Level)
		buckets[r] = append(buckets[r], x)
	}
	idx := 0
	for r := 3; r >= 1; r-- {
		for _, x := range buckets[r] {
			list[idx] = x
			idx++
		}
	}
}

// nullableStr 取可空字符串列（NULL → 空串）
func nullableStr(row map[string]any, key string) string {
	v := row[key]
	if v == nil {
		return ""
	}
	s, _ := v.(string)
	return s
}
