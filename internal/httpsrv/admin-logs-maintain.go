// 管理端请求日志维护：日志清理（含载荷文件）与单条载荷查看。
//
// 从 adminlogs.go 拆出（原文件超 200 行硬上限）。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// adminLogsPurge 日志清理（按保留天数，同时清理载荷文件）
func (s *Server) adminLogsPurge(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)
	// 兼容两种字段名：前端 admin-logs.js 发的是 keep_days，
	// 而后端曾只读 days —— 字段名不匹配时 appInt 返回 0，于是
	// 「保留最近 7 天」被当成「清空全部」执行。这是真实发生过的事故，
	// 因此两个名字都认。
	// 「全部清空」必须显式表达，不能靠「字段取不到」推断：
	//   1) 明确传 keep_days/days = 0 —— 这正是前端 admin-logs.js 的做法
	//      （prompt 写明「输入 0 表示全部清空」，删前还有一次 confirm 弹窗），
	//      所以「字段存在且为 0」本身就是管理员确认过的意图。
	//   2) 传 confirm=1（脚本/其它调用方）。
	// 两个字段都没有 → 400「请指定保留天数」，不再默认全清。
	keepDays, hasKeep := purgeDays(body)
	if !hasKeep && appInt(body, "confirm") != 1 {
		apiErr(w, "请指定保留天数", 400)
		return
	}
	if hasKeep && keepDays < 0 {
		apiErr(w, "保留天数不能为负数", 400)
		return
	}
	// 保留期上限 365 天：防止前端被改成极大值后「看似没清、实则全留」
	if keepDays > 365 {
		keepDays = 365
	}
	if keepDays <= 0 {
		// 清空全部：日志与载荷文件一起清，避免留下孤儿文件白占磁盘。
		// 注意：日汇总表 usage_daily 与累计表 usage_totals **不删**——
		// 那正是「清日志后图表历史仍在」的实现基础。
		affected, _, err := s.App.DB.Exec("DELETE FROM request_logs")
		if err != nil {
			apiErr(w, "清理失败", 500)
			return
		}
		s.App.DB.Exec("DELETE FROM request_payload_parts")
		purged := s.App.PayloadPurgeAll()
		s.App.CacheClear("all")
		// affected 与 deleted **都返回**：前者是既有契约（老前端/脚本在用），
		// 后者是前端 admin-logs.js 实际读的字段名。之前只给 affected，
		// 前端读 result.data.deleted 得到 undefined，于是提示「已清理 undefined 条日志」。
		apiOK(w, map[string]any{
			"affected": affected, "deleted": affected, "payload_files": purged,
		})
		return
	}
	cutoff := s.App.Now().AddDate(0, 0, -keepDays).Format("2006-01-02 15:04:05")
	affected, _, err := s.App.DB.Exec("DELETE FROM request_logs WHERE created_at < ?", cutoff)
	if err != nil {
		apiErr(w, "清理失败", 500)
		return
	}
	// 同步清理该保留期之前的载荷文件（按日期目录整目录删，比逐条删快得多）
	cutoffDay := s.App.Now().AddDate(0, 0, -keepDays).Format("2006-01-02")
	purged := s.App.PayloadPurgeBefore(cutoffDay)
	// affected 与 deleted **都返回**（同上）：前端读的是 deleted。
	apiOK(w, map[string]any{
		"affected": affected, "deleted": affected, "payload_files": purged,
	})
}

// purgeDays 读保留天数（keep_days 与 days 都认）
//
// 返回 (天数, 是否显式传了该字段)。前端 admin-logs.js 发的是 keep_days，
// 早期后端只读 days —— 字段名不匹配时 appInt 返回 0，于是「保留最近 7 天」
// 被当成「清空全部」执行（真实事故）。这里把「没传」与「传了 0」区分开：
// 前者必须报错，后者是管理员明确要求全清。
func purgeDays(body map[string]any) (int, bool) {
	for _, k := range []string{"keep_days", "days"} {
		if v, ok := body[k]; ok && v != nil {
			return appInt(body, k), true
		}
	}
	return 0, false
}

// adminLogPayload 查看单条请求的完整载荷
func (s *Server) adminLogPayload(w http.ResponseWriter, r *http.Request) {
	// 载荷记录默认关闭：明确告知前端（前端据此隐藏按钮）
	//
	// id 的取法必须兼容两种传参：前端 admin-logs-render.js 用的是
	// GET ?route=log_payload&id=N（query），早期这里只读 JSON body，
	// 于是 logID 恒为 0，点「查看请求载荷」永远拿不到内容。
	logID := 0
	if v := strings.TrimSpace(r.URL.Query().Get("id")); v != "" {
		logID = app.AtoiSafe(v)
	}
	if logID <= 0 {
		if body, err := decodeJSONBody(r); err == nil {
			logID = appInt(body, "id")
		}
	}
	if logID <= 0 {
		apiErr(w, "参数错误：缺少日志 id", 400)
		return
	}
	// 文件优先（完整无截断），读不到回落到库里正文与分段表
	reqBody, upErr, path := s.App.PayloadDetail(int64(logID))
	apiOK(w, map[string]any{
		"request_body":   reqBody,
		"upstream_error": upErr,
		"payload_path":   path,
		"source":         payloadSource(reqBody, upErr, path),
	})
}
