// 本文件由 adminusergrant.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"net/http"
)

// grantReset 清零已用量
//
// 两种粒度（多批次改造后新增 batch_id）：
//
//	传 batch_id → 只清零该批次（该批重新给满，其它批不受影响）
//	不传       → 清零该用户**全部**批次的已用量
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
//
// 两种粒度（多批次改造后新增 batch_id）：
//
//	传 batch_id → 只删该批次（其它批照常生效）
//	不传       → 收回该用户**全部**额度
func (s *Server) grantDel(w http.ResponseWriter, r *http.Request) {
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
		if s.findBatch(uid, batchID) == nil {
			apiErr(w, "该批次不存在或不属于该用户", 404)
			return
		}
		if err := s.App.GrantDeleteBatch(uid, batchID); err != nil {
			apiErr(w, "收回失败", 500)
			return
		}
	} else {
		if err := s.App.GrantDelete(uid); err != nil {
			apiErr(w, "收回失败", 500)
			return
		}
	}
	apiOK(w, map[string]any{
		"grant":   s.grantView(uid, s.App.UserGrantSet(uid)),
		"batches": s.grantBatchesView(uid),
	})
}
