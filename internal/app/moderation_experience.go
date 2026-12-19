// 判定经验库：把 AI 确认放行的「结构」记下来，下次同结构直接放行不再问 AI。
//
// 记结构不记原文：改一个字原文就不同，命中部位附近的词和骨架才是稳定的。
// 放行与违规都留档：违规样本供后台识别名单没覆盖的新写法。
package app

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// moderationExperienceMinHits 同结构至少被确认放行几次才写进库
//
// 一次结论可能是偶然（AI 判错、文本被截断），两次一致才算规律。
const moderationExperienceMinHits = 2

// moderationExperienceWindow 指纹取样窗口（rune）：命中词前后各取多少字
const moderationExperienceWindow = 160

// moderationExperienceBlocksDefault 违规样本查询的默认条数
const moderationExperienceBlocksDefault = 20

// ModerationExperienceFingerprint 算一段文本的结构指纹。
//
// 输入是「已压平的正文」，不是原文：空格、标点、大小写都不该影响同一个
// 结构被识别为同一个。meta 参与计算，避免把不同来源的内容混成一条。
func ModerationExperienceFingerprint(text string, meta ...string) string {
	sq := squashText(strings.ToLower(text))
	if len([]rune(sq)) > moderationExperienceWindow*2 {
		rs := []rune(sq)
		sq = string(rs[:moderationExperienceWindow*2])
	}
	h := sha256.New()
	h.Write([]byte(sq))
	for _, m := range meta {
		h.Write([]byte("\x00" + m))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ModerationExperienceHit 该结构是否已被确认放行过
//
// 查不到、库不可用、表不存在都返回 false：宁可不复用也不出错。
func (a *App) ModerationExperienceHit(fingerprint string) bool {
	if a == nil || a.DB == nil || fingerprint == "" {
		return false
	}
	rows, err := a.DB.Query(
		"SELECT hits FROM moderation_experience WHERE fingerprint = ? AND verdict = 'pass' LIMIT 1",
		fingerprint)
	if err != nil || len(rows) == 0 {
		return false
	}
	return intOf(rows[0], "hits") >= moderationExperienceMinHits
}

// ModerationExperienceRecord 记录一次「AI 确认放行」
//
// 用 upsert：同结构反复出现只累加次数，不产生重复行。
// 失败只忽略，不影响请求。
func (a *App) ModerationExperienceRecord(fingerprint, sample string) {
	if a == nil || a.DB == nil || fingerprint == "" {
		return
	}
	if len([]rune(sample)) > moderationExperienceWindow*2 {
		rs := []rune(sample)
		sample = string(rs[:moderationExperienceWindow*2])
	}
	_, _, _ = a.DB.Exec(
		"INSERT INTO moderation_experience (fingerprint, verdict, hits, sample) VALUES (?, 'pass', 1, ?) "+
			"ON DUPLICATE KEY UPDATE hits = hits + 1, sample = COALESCE(sample, VALUES(sample))",
		fingerprint, sample)
}

// ModerationExperienceRecordBlock 记录一次「判违规」
//
// 同结构重复出现累加次数；已有放行记录的指纹改判为违规，不再被放行查询命中。
// 失败只忽略，不影响请求。
func (a *App) ModerationExperienceRecordBlock(fingerprint, sample, reason string) {
	if a == nil || a.DB == nil || fingerprint == "" {
		return
	}
	if len([]rune(sample)) > moderationExperienceWindow*2 {
		rs := []rune(sample)
		sample = string(rs[:moderationExperienceWindow*2])
	}
	_, _, _ = a.DB.Exec(
		"INSERT INTO moderation_experience (fingerprint, verdict, hits, sample, reason) VALUES (?, 'block', 1, ?, ?) "+
			"ON DUPLICATE KEY UPDATE verdict = 'block', hits = hits + 1, "+
			"sample = COALESCE(sample, VALUES(sample)), reason = VALUES(reason)",
		fingerprint, sample, reason)
}

// ModerationExperienceItem 后台展示的一条判定经验
type ModerationExperienceItem struct {
	Fingerprint string
	Sample      string
	Hits        int
	Reason      string
	UpdatedAt   string
}

// ModerationExperienceBlocks 返回最近的高频违规样本
//
// 只取 verdict=block：名单没认出来的新写法按命中次数排前面。
// 库不可用或查不到返回空切片，不报错。
func (a *App) ModerationExperienceBlocks(limit int) []ModerationExperienceItem {
	if a == nil || a.DB == nil {
		return nil
	}
	if limit <= 0 {
		limit = moderationExperienceBlocksDefault
	}
	rows, err := a.DB.Query(
		"SELECT fingerprint, sample, hits, reason, updated_at FROM moderation_experience "+
			"WHERE verdict = 'block' ORDER BY hits DESC, updated_at DESC LIMIT ?",
		limit)
	if err != nil {
		return nil
	}
	items := make([]ModerationExperienceItem, 0, len(rows))
	for _, r := range rows {
		items = append(items, ModerationExperienceItem{
			Fingerprint: strOf(r, "fingerprint"),
			Sample:      strOf(r, "sample"),
			Hits:        intOf(r, "hits"),
			Reason:      strOf(r, "reason"),
			UpdatedAt:   strOf(r, "updated_at"),
		})
	}
	return items
}
