// 判定经验库：把 AI 确认放行的「结构」记下来，下次同结构直接放行不再问 AI。
//
// 记结构不记原文：改一个字原文就不同，命中部位附近的词和骨架才是稳定的。
// 只缓存放行：拦错了会误封真实用户且无处申诉，放行错了顶多漏一次。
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
