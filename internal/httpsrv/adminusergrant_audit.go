// 后台额度包变更审计（2026-12-07，审查 #7）。
//
// ## 为什么必须有
//
// 额度包决定的是「谁能用哪些付费模型」——比余额更值钱的权限。签到、卡密、
// 互转、充值都写了 AuditWrite，唯独发放/修改/收回三处一条都没有：管理员
// （或被盗的后台会话）给自己发一份「不限量 + 永不过期 + 全档位」的包，事后
// 查不到谁发的、什么时候发的、改过几次。
//
// ## 落到哪张表、为什么
//
// 用现有入口 app.AuditWrite → balance_audit_logs（auditlog.go）。
//
//	type      用 adjust：余额本身没变（额度包不是钱），但这是**人主动改**的
//	          动作，与 recharge / checkin / convert 必须分开才能筛选
//	operator  管理员名（sess.Name）；取不到时写 admin，绝不写空串——
//	          空操作人的审计等于没有审计
//	ref_type  grant_batch、ref_id 批次 id：按 id 可直接搜出这条包的全部变更
//	remark   额度/档位/有效期/类型/已用量（改前后各一份）
//	          该表没有「任意字段」的位置，而 remark 是管理端 audit_logs 页
//	          唯一可以全文搜索的列，所以关键值必须写在这里
//
// 余额三项快照照旧取当前值：额度包变更不动 users.balance，所以
// before == after 是**事实**而不是漏读。
package httpsrv

import (
	"strings"

	"aiapigo/internal/app"
	"aiapigo/internal/app/usergrant"
)

// 三个动作的审计前缀（与 route 一一对应，便于按备注搜索）
const (
	grantAuditAdd  = "发放额度包"
	grantAuditSave = "修改额度包"
	grantAuditDel  = "收回额度包"
	// grantAuditResume 解除一次「输出异常自动暂停」。与上面三个动作同级：
	// 它同样是「谁在什么时候改变了这个用户能用多少额度」的答案。
	grantAuditResume = "恢复额度包（解除异常暂停）"
)

// auditGrantChange 记一条后台额度包变更审计
//
// before/after 至少一个非 nil：发放只有 after，收回只有 before，修改两个都有。
// 调用点必须在**写库成功之后**调用（失败的动作不该留下「已发放」的账）。
func (s *Server) auditGrantChange(sess *session, uid int, action string, before, after *usergrant.Grant) {
	if s == nil || s.App == nil || uid <= 0 {
		return
	}
	operator := "admin"
	if sess != nil && strings.TrimSpace(sess.Name) != "" {
		operator = sess.Name
	}
	refID := ""
	if after != nil {
		refID = app.Itoa(after.ID)
	} else if before != nil {
		refID = app.Itoa(before.ID)
	}
	note := action
	switch {
	case before == nil && after != nil:
		note += "（新增）：" + grantAuditSummary(after)
	case before != nil && after == nil:
		note += "（收回）：" + grantAuditSummary(before)
	default:
		note += "：" + grantAuditSummary(before) + " → " + grantAuditSummary(after)
	}
	snap := s.App.SnapshotOf(uid)
	s.App.AuditWrite(app.AuditEvent{
		UserID:   uid,
		Type:     app.AuditTypeAdjust,
		Amount:   0, // 额度包不是钱：余额一分未动
		Before:   snap,
		After:    snap,
		Remark:   note,
		Operator: operator,
		RefType:  "grant_batch",
		RefID:    refID,
	})
}

// grantAuditSummary 额度包关键值的紧凑摘要（额度/已用/档位/到期/类型/封顶口径）

// 纯函数，便于单测钉住字段口径：这串字是事后唯一能回答「改前是多少」的东西，
// 少写一项就等于那条审计没有该项信息。
func grantAuditSummary(g *usergrant.Grant) string {
	if g == nil {
		return "-"
	}
	limit := "不限量"
	if g.TokenLimit > 0 {
		limit = app.Itoa64(g.TokenLimit)
	}
	expire := "永不过期"
	if e := strings.TrimSpace(g.ExpireAt); e != "" {
		expire = e
	}
	kind := usergrant.GrantKindName(g.Kind)
	if kind == "" {
		kind = g.Kind
	}
	out := "额度 " + limit + "（已用 " + app.Itoa64(g.TokenUsed) + "），档位 " +
		grantMaskText(g.TierMask) + "，到期 " + expire + "，类型 " + kind +
		"，封顶 " + usergrant.DeductModeName(g.DeductMode)
	// 暂停状态只在被暂停时追加：正常包多两个字会让每条审计都变长，
	// 而正常包占绝大多数。被暂停的包则必须写清楚原因与时刻——
	// 「为什么停他」正是事后唯一要回答的问题。
	if g.Paused {
		out += "，已暂停（" + g.PauseReason + "，" + g.PauseAt + "）"
	}
	return out
}

// grantMaskText 档位掩码的二进制写法（位 -> 档位的对应关系一眼可见）
func grantMaskText(mask int) string {
	if mask <= 0 {
		return "0"
	}
	out := ""
	for i := 31; i >= 0; i-- {
		if mask&(1<<uint(i)) != 0 {
			out += "1"
		} else if out != "" {
			out += "0"
		}
	}
	return "0b" + out
}

// latestGrantBatchID 取「刚插入的那个批次」的 id（供审计 ref_id 用）
//
// ## 为什么要反查
//
// usergrant.Store.AddBatch 的 INSERT 丢掉了自增 id（它返回 error，不返回 id），
// 而审计要记「对象」——没有 id 就只能写一句「给某人发了一份包」，事后无法
// 定位到具体哪一行、也无法确认后来被打开展示的是不是同一份。
//
// 判据是 (user_id, remark) 取最大 id：刚插进去的那一行必然是最大 id。
// ## 已知偏差
//
// 两个管理员同时给同一用户发**同一备注**的包时，审计可能指到对方那一行
// （两份包的额度/档位/有效期本来就一模一样，唯一区别是 id；而按用户+时间
// 仍能找到两条审计记录）。为此不引入额外事务：审计的价值是「谁在什么时候
// 改了什么」，不是「精确到行的外键」。
func (s *Server) latestGrantBatchID(uid int, remark string) int {
	if s == nil || s.App == nil || s.App.DB == nil || uid <= 0 {
		return 0
	}
	row, err := s.App.DB.QueryRow(
		"SELECT id FROM user_extra_grant_batches WHERE user_id = ? AND remark = ? "+
			"ORDER BY id DESC LIMIT 1", uid, strings.TrimSpace(remark))
	if err != nil || row == nil {
		return 0
	}
	return appInt(row, "id")
}
