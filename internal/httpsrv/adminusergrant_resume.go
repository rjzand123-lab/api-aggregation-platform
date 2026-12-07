// 额度包「恢复」与「手动暂停」的管理端接口（2026-12-07）。
//
// 从 adminusergrant.go 拆出：那个文件加完 resume 路由后到 200+ 行，
// 而本文件的动作与增删改不是同一类——增删改是「配置额度」，
// 这里是「处置一次安全事件」，两者的审计口径与失败处理都不同。
//
// ## 为什么恢复要单独一个路由，而不是让管理员改 enabled
//
// 改 enabled 只是「停用/启用」一个布尔值，它不动输出基线。被自动暂停的
// 包若只是重新启用，用户下一次调用立刻再次越线——表现为「点了恢复，
// 一刷新又暂停了」，管理员会以为功能坏了。
//
// 恢复要做三件事，必须原子完成：清暂停、清可疑、把输出基线抬到当前
// 已用输出（见 usergrant.ResumeBatch）。
package httpsrv

import (
	"net/http"
)

// grantResume 恢复一份被暂停的额度（管理员核实后使用）
//
// 安全边界与其它额度接口一致：batch_id 必须属于该用户，否则 404
// （防越权恢复别人的额度）。
func (s *Server) grantResume(w http.ResponseWriter, r *http.Request, sess *session) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	uid := appInt(body, "id")
	batchID := appInt(body, "batch_id")
	if uid <= 0 || batchID <= 0 {
		apiErr(w, "参数错误：需要 id 与 batch_id", 400)
		return
	}
	cur := s.findBatch(uid, batchID)
	if cur == nil {
		apiErr(w, "该批次不存在或不属于该用户", 404)
		return
	}
	if !cur.Paused {
		// 没被暂停就没什么可恢复的。返回成功而不是报错：管理员可能
		// 同时开了两个后台标签，另一个已经点过恢复——那种情况下
		// 报错只会让他以为操作失败，然后再点一遍。
		apiOK(w, map[string]any{
			"grant":   s.grantView(uid, s.App.UserGrantSet(uid)),
			"batches": s.grantBatchesView(uid),
			"note":    "该额度当前未被暂停，无需恢复",
		})
		return
	}
	if err := s.App.GrantResumeBatch(uid, batchID); err != nil {
		apiErr(w, "恢复失败", 500)
		return
	}
	// 审计：恢复是「解除了一个安全处置」，与发放/修改同等重要。
	// 改前快照里带着暂停状态与原因，事后能回答「为什么当时停了他」。
	after := s.findBatch(uid, batchID)
	s.auditGrantChange(sess, uid, grantAuditResume, cur, after)
	apiOK(w, map[string]any{
		"grant":   s.grantView(uid, s.App.UserGrantSet(uid)),
		"batches": s.grantBatchesView(uid),
	})
}
