// 条款确认留痕（user_notice_acks）—— 2026-12-07。
//
// ## 为什么要一张表，而不是继续用 Redis 的 notice:seen
//
// 已有的 noticeSeen 是「别重复弹窗」的产品状态：Redis、TTL 一年、写入失败静默。
// 而这里要的是**证据**：用户在某时某 IP 对某一版条款点了「我已阅读并同意」。
// 两者目的不同，混在一起会同时坏掉两件事——证据不能因为 Redis 重启就消失，
// 提示状态也不该因为写库失败而让页面报错。
//
// ## 法律上它挡的是什么
//
// 《消费者权益保护法》第二十六条、《实施条例》第十七条与第十九条要求经营者对
// 与消费者有重大利害关系的格式条款（退款、作废、违约处理）**以显著方式提请注意**，
// 并对「不适用无理由退货」等事项取得消费者**主动确认**；「未经消费者确认，
// 经营者不得拒绝无理由退货」。所以前端那个强制停留 3 秒的确认弹窗不是装饰，
// 它产生这条记录——没有记录，争议时等于没做过提示。
//
// ## 为什么主键是 (user_id, notice_id) 而不是自增 id
//
// 同一用户对同一版条款反复确认没有意义，只保留一次即可；换新版本（notice_id 变）
// 自然是一条新记录。用复合主键让「重复提交」在数据库层幂等，不需要应用层查重。
package app

import "strings"

// schemaMigrationNoticeAckTables 条款确认留痕表
//
// 由 migrate_part3.go 的迁移入口合并执行（与其他 schemaMigration*Tables 一起遍历，
// IF NOT EXISTS 幂等）。
var schemaMigrationNoticeAckTables = []string{
	strings.Join([]string{
		"CREATE TABLE IF NOT EXISTS `user_notice_acks` (",
		"  `user_id` int(10) unsigned NOT NULL COMMENT 'users.id',",
		"  `notice_id` varchar(48) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '条款标识，如 refund-rules-20261207；换版本即换标识',",
		"  `notice_version` varchar(32) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '条款版本号，与页面展示一致',",
		"  `scene` varchar(32) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '确认场景，如 shop_buy_quota',",
		"  `ip` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '确认时的客户端 IP（与限速同一套真实 IP 判定）',",
		"  `ua_hash` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT 'User-Agent 的 sha256；存哈希不存原文，够做同一设备比对',",
		"  `dwell_ms` int(11) NOT NULL DEFAULT '0' COMMENT '确认前实际停留时长(毫秒)，用于事后判断是否脚本瞬间点击',",
		"  `accepted_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP COMMENT '首次确认时刻（重复提交不覆盖）',",
		"  `updated_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,",
		"  PRIMARY KEY (`user_id`,`notice_id`),",
		"  KEY `idx_notice_time` (`notice_id`,`accepted_at`)",
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='条款确认留痕（用户主动勾选/同意的证据，不参与业务逻辑）'",
	}, "\n"),
}

// NoticeAck 一条确认记录
type NoticeAck struct {
	UserID   int
	NoticeID string
	Version  string
	Scene    string
	IP       string
}

// RecordNoticeAck 写入一条确认记录（幂等：同一用户同一 notice_id 只保留首次时刻）
//
// dwell_ms 记录前端实际停留时长。它**不是权限判据**——不能因为停留短就拒绝购买，
// 那会误伤所有正常用户；它只是事后判断「这条确认是不是脚本刷出来的」的依据。
func (a *App) RecordNoticeAck(ack NoticeAck, uaHash string, dwellMs int) error {
	if a.DB == nil || ack.UserID <= 0 || ack.NoticeID == "" {
		return nil
	}
	if dwellMs < 0 {
		dwellMs = 0
	}
	_, _, err := a.DB.Exec(
		"INSERT INTO user_notice_acks (user_id, notice_id, notice_version, scene, ip, ua_hash, dwell_ms) "+
			"VALUES (?,?,?,?,?,?,?) "+
			"ON DUPLICATE KEY UPDATE notice_version = VALUES(notice_version), "+
			"scene = VALUES(scene), ip = VALUES(ip), ua_hash = VALUES(ua_hash), dwell_ms = VALUES(dwell_ms)",
		ack.UserID, ack.NoticeID, truncateString(ack.Version, 32), truncateString(ack.Scene, 32),
		truncateString(ack.IP, 64), truncateString(uaHash, 64), dwellMs)
	return err
}

// NoticeAckVersion 该用户对这条条款已确认的版本（空串 = 未确认）
//
// 只回版本号：前端需要的是「这一版确认过没有」，其余字段是给人工核查用的。
func (a *App) NoticeAckVersion(userID int, noticeID string) string {
	if a.DB == nil || userID <= 0 || noticeID == "" {
		return ""
	}
	row, err := a.DB.QueryRow(
		"SELECT notice_version FROM user_notice_acks WHERE user_id = ? AND notice_id = ? LIMIT 1",
		userID, noticeID)
	if err != nil || row == nil {
		return ""
	}
	return strOf(row, "notice_version")
}
