// 本文件由 adminrelaylist.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// relayProtocolItems 组装协议自检行（对齐 PHP relay_status_items）
//
// sources 的 enabled/total 从源列表统计；models 取该协议所有源里的模型并集
// 再与 model_catalog 求交（PHP 同样用 catalog 过滤，避免展示未上架的模型）。
func (s *Server) relayProtocolItems(sources []map[string]any) []map[string]any {
	// 协议 → 启用/总数
	type cnt struct{ enabled, total int }
	stats := map[string]*cnt{}
	for _, it := range sources {
		proto, _ := it["protocol"].(string)
		if proto == "" {
			continue
		}
		if stats[proto] == nil {
			stats[proto] = &cnt{}
		}
		stats[proto].total++
		if appInt(map[string]any{"v": it["status"]}, "v") == 1 {
			stats[proto].enabled++
		}
	}

	// model_catalog 白名单
	catalog := map[string]bool{}
	if rows, err := s.App.DB.Query("SELECT model_name FROM model_catalog"); err == nil {
		for _, r := range rows {
			catalog[strOf(r, "model_name")] = true
		}
	}

	out := make([]map[string]any, 0, len(relayProtocols))
	for _, meta := range relayProtocols {
		id := meta.ID

		// 该协议所有源的模型并集
		modelSet := map[string]bool{}
		for _, it := range sources {
			if proto, _ := it["protocol"].(string); proto != id {
				continue
			}
			var ms []string
			if json.Unmarshal([]byte(strOf(it, "models")), &ms) != nil {
				continue
			}
			for _, m := range ms {
				if m != "" && (len(catalog) == 0 || catalog[m]) {
					modelSet[m] = true
				}
			}
		}

		st := stats[id]
		enabled, total := 0, 0
		if st != nil {
			enabled, total = st.enabled, st.total
		}

		out = append(out, map[string]any{
			"id":          id,
			"name":        meta.Name,
			"note":        meta.Note,
			"credential":  meta.Credential,
			"default_url": meta.DefaultURL,
			"auth_kind":   meta.AuthKind,
			"impl_files":  relayImplFiles(meta.FilePrefix, meta.Expected),
			"sources":     map[string]any{"enabled": enabled, "total": total},
			"models":      len(modelSet),
			"probe":       map[string]any{"state": "unknown", "checked_at": 0},
		})
	}
	return out
}

// relayImplFiles 统计某协议的实现文件
//
// 判据与 PHP 侧**刻意不同**：PHP 一个功能一个文件（workbuddy-auth.php /
// workbuddy-refresh.php / ...），Go 按包内的职责合并（workbuddy.go 同时含
// auth+refresh，workbuddy_probe.go 含 catalog+probe），文件数天然更少。
// 若照抄 PHP 的「按后缀逐个比对」，Go 会永远显示「缺失 4 个」——
// 那是把架构差异误报成缺陷，管理员会以为渠道没实现完整。
//
// 因此这里只判定「该协议是否有实现」：存在任意以协议前缀命名的实现文件即算完整，
// 并把实际文件列在 present 里，方便对照排障。
func relayImplFiles(prefix string, _ []string) map[string]any {
	base := ""
	if exe, err := os.Executable(); err == nil {
		d := filepath.Dir(exe)
		if filepath.Base(d) == "bin" {
			d = filepath.Dir(d)
		}
		base = filepath.Join(d, "internal", "app")
	}
	if base == "" {
		return map[string]any{"total": 0, "present": 0, "missing": []string{}, "files": []string{}}
	}

	files := []string{}
	entries, _ := os.ReadDir(base)
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		if strings.HasPrefix(name, prefix+"_") || strings.HasPrefix(name, prefix+"-") ||
			name == prefix+".go" {
			files = append(files, name)
		}
	}
	sort.Strings(files)

	missing := []string{}
	if len(files) == 0 {
		missing = []string{prefix + ".go（未找到该协议的实现文件）"}
	}
	return map[string]any{
		"total":   len(files),
		"present": len(files),
		"missing": missing,
		"files":   files,
	}
}
