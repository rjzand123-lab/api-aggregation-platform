// 管理端「用户额外额度」接口（多批次版，2026-11-25 改造）。
// 详细决策记录已移入知识库与提交说明。
package httpsrv

import (
	"aiapigo/internal/app"
	"aiapigo/internal/app/usergrant"
	"net/http"
	"strings"
)

// adminUserGrant 用户额外额度管理
func (s *Server) adminUserGrant(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "user_grant_get":
		s.grantGet(w, r)
	case "user_grant_add":
		s.grantAdd(w, r, sess)
	case "user_grant_save":
		s.grantSave(w, r, sess)
	case "user_grant_reset":
		s.grantReset(w, r)
	case "user_grant_del":
		s.grantDel(w, r, sess)
	case "user_grant_usage":
		s.grantUsage(w, r)
	case "user_grant_resume":
		s.grantResume(w, r, sess)
	default:
		apiErr(w, "未知路由", 404)
	}
}

// grantAdd 新增一份额度（追加，不覆盖已有的任何一份）
// 详细决策记录已移入知识库与提交说明。
func (s *Server) grantAdd(w http.ResponseWriter, r *http.Request, sess *session) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	uid := appInt(body, "id")
	if uid <= 0 {
		apiErr(w, "参数错误", 400)
		return
	}
	if user, err := s.App.UserByID(uid); err != nil || user == nil {
		apiErr(w, "用户不存在或已禁用", 404)
		return
	}

	g, ok := s.parseGrantFields(w, body, uid)
	if !ok {
		return
	}
	g.TokenUsed = 0 // 新批次：已用量从 0 开始（不能继承别的批次的用量）
	g.Enabled = true
	// 版本（高峰版/均衡版/谷价版）与备注合并：版本不是独立列，它是备注里
	// 的标记，峰时约束据此判定（见 usergrant/peak_cap.go 的 PeakMode）。
	// 后台选「谷价版」= 备注里带「谷价版」，发出去就自动只给谷时用。
	g.Remark = app.ApplyPlanVersionToRemark(
		strOf(body, "version"), strings.TrimSpace(strOf(body, "remark")))

	if err := s.App.GrantAddBatch(g); err != nil {
		apiErr(w, "新增失败", 500)
		return
	}
	g.ID = s.latestGrantBatchID(uid, g.Remark)
	s.auditGrantChange(sess, uid, grantAuditAdd, nil, g)
	apiOK(w, map[string]any{
		"grant":   s.grantView(uid, s.App.UserGrantSet(uid)),
		"batches": s.grantBatchesView(uid),
	})
}

// grantSave 修改**指定批次**的配置
//
// 必须传 batch_id：改造后一个用户有多份，不指定改哪一份就是歧义操作。
// 若确实只想改「唯一那一份」，前端会带上它的 id。
func (s *Server) grantSave(w http.ResponseWriter, r *http.Request, sess *session) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	uid := appInt(body, "id")
	batchID := appInt(body, "batch_id")
	if uid <= 0 {
		apiErr(w, "参数错误", 400)
		return
	}
	if user, err := s.App.UserByID(uid); err != nil || user == nil {
		apiErr(w, "用户不存在或已禁用", 404)
		return
	}
	if batchID <= 0 {
		apiErr(w, "缺少 batch_id：改造后一个用户可有多份额度，必须指定改哪一份", 400)
		return
	}
	// 越权防护：该批次必须属于这个用户
	cur := s.findBatch(uid, batchID)
	if cur == nil {
		apiErr(w, "该批次不存在或不属于该用户", 404)
		return
	}

	g, ok := s.parseGrantFields(w, body, uid)
	if !ok {
		return
	}
	g.ID = batchID
	// 保留已有已用量：保存配置不应该把用户已消耗的额度清零
	// （管理员调一下扣费模式就白送一整份额度，那是漏洞）
	g.TokenUsed = cur.TokenUsed
	// 默认沿用原启用状态，而不是无条件置 true。
	//
	// 旧实现写死 `g.Enabled = true`：管理员为了排查问题把某份包停用后，
	// 只要再点一次「保存」（哪怕只改备注），它就被悄悄重新启用——
	// 界面上没有任何提示，而用户那边额度突然又能用了。
	g.Enabled = cur.Enabled
	// 版本与备注合并。没传备注时用原备注，避免「保存一次就丢备注」；
	// 但**版本必须能改**：发错版本（该发谷价发成高峰）只能靠这里纠正，
	// 收回重发会连已用量一起丢。
	remark := strings.TrimSpace(strOf(body, "remark"))
	if remark == "" {
		remark = cur.Remark
	}
	g.Remark = app.ApplyPlanVersionToRemark(strOf(body, "version"), remark)
	// 没传 kind 就保留原值，理由同 remark：老前端不带这个字段，
	// 若按「不传=赠送」处理，管理员改一次有效期就会把付费包悄悄降成赠送，
	// 用户限速跟着掉，而界面上什么提示都没有。
	if _, ok := body["kind"]; !ok || strings.TrimSpace(strOf(body, "kind")) == "" {
		g.Kind = cur.Kind
	}
	if v, ok := body["enabled"]; ok && v != nil {
		g.Enabled = appInt(body, "enabled") == 1
	}

	if err := s.App.GrantUpdateBatch(g); err != nil {
		apiErr(w, "保存失败", 500)
		return
	}
	// 审计带上改前（cur，保存前现读的那一份）与改后（g）的关键值：
	// 「把 token_limit 抬高」是这条链路上最需要留痕的动作。
	s.auditGrantChange(sess, uid, grantAuditSave, cur, g)
	apiOK(w, map[string]any{
		"grant":   s.grantView(uid, s.App.UserGrantSet(uid)),
		"batches": s.grantBatchesView(uid),
	})
}

// findBatch 在用户的批次里找指定 id（找不到返回 nil）
func (s *Server) findBatch(uid, batchID int) *usergrant.Grant {
	for _, g := range s.App.UserGrantSet(uid).Grants {
		if g != nil && g.ID == batchID {
			return g
		}
	}
	return nil
}

// ---- 合并自 adminusergrant_part2.go ----

// 本文件由 adminusergrant.go 按职责拆分而来（原文件超 200 行硬上限）。

// grantReset 清零已用量
// 详细决策记录已移入知识库与提交说明。
func (s *Server) grantReset(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	uid := appInt(body, "id")
	batchID := appInt(body, "batch_id")
	if uid <= 0 {
		apiErr(w, "参数错误", 400)
		return
	}
	if s.App.UserGrantSet(uid).Len() == 0 {
		apiErr(w, "该用户没有额外额度", 404)
		return
	}
	if batchID > 0 {
		// 越权防护：该批次必须属于这个用户
		if s.findBatch(uid, batchID) == nil {
			apiErr(w, "该批次不存在或不属于该用户", 404)
			return
		}
		if err := s.App.GrantResetUsedBatch(uid, batchID); err != nil {
			apiErr(w, "清零失败", 500)
			return
		}
	} else {
		if err := s.App.GrantResetUsed(uid); err != nil {
			apiErr(w, "清零失败", 500)
			return
		}
	}
	apiOK(w, map[string]any{
		"grant":   s.grantView(uid, s.App.UserGrantSet(uid)),
		"batches": s.grantBatchesView(uid),
	})
}

// grantDel 收回额度
// 详细决策记录已移入知识库与提交说明。
func (s *Server) grantDel(w http.ResponseWriter, r *http.Request, sess *session) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	uid := appInt(body, "id")
	batchID := appInt(body, "batch_id")
	if uid <= 0 {
		apiErr(w, "参数错误", 400)
		return
	}
	if batchID > 0 {
		// 越权防护：该批次必须属于这个用户
		cur := s.findBatch(uid, batchID)
		if cur == nil {
			apiErr(w, "该批次不存在或不属于该用户", 404)
			return
		}
		if err := s.App.GrantDeleteBatch(uid, batchID); err != nil {
			apiErr(w, "收回失败", 500)
			return
		}
		s.auditGrantChange(sess, uid, grantAuditDel, cur, nil)
	} else {
		// 收回全部：先把改前的批次快照下来，再删——删完就再也读不到了
		before := s.App.UserGrantSet(uid).Grants
		if err := s.App.GrantDelete(uid); err != nil {
			apiErr(w, "收回失败", 500)
			return
		}
		for _, g := range before {
			s.auditGrantChange(sess, uid, grantAuditDel, g, nil)
		}
	}
	apiOK(w, map[string]any{
		"grant":   s.grantView(uid, s.App.UserGrantSet(uid)),
		"batches": s.grantBatchesView(uid),
	})
}
