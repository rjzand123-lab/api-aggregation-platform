// 后台：数据表访问频率（只读，2026-12-06）。
//
// 一条路由：
//
//	table_stats   ro: true   表名 → 读取/写入次数，按读次数降序
//
// 数据来自进程内存计数（见 internal/app/tablestats.go），不落库、不读 DB，
// 因此这条路由本身不会影响它统计的计数（不会自我观察）。
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
)

// adminTableStats 路由分发
func (s *Server) adminTableStats(w http.ResponseWriter, r *http.Request, _ string, _ *session) {
	rows := s.App.TableStatsSnapshot()
	items := make([]map[string]any, 0, len(rows))
	var totalReads, totalWrites int64
	for _, x := range rows {
		totalReads += x.Reads
		totalWrites += x.Writes
		items = append(items, map[string]any{
			"table":  x.Table,
			"reads":  x.Reads,
			"writes": x.Writes,
			"total":  x.Total,
		})
	}
	apiOK(w, map[string]any{
		"items": items,
		"summary": map[string]any{
			"tables":  len(items),
			"reads":   totalReads,
			"writes":  totalWrites,
			"skipped": app.TableStatsSkipped(),
		},
	})
}
