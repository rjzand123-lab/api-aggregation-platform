// 历史请求日志的会话标识回填（一次性运维命令，2026-12-15）。
//
// 用途：升级前没落 session_fp / session_msg_count，老记录无法按会话折叠。
// 本命令按 payload_path 读回历史请求体，用与线上**同一个** SessionFingerprint
// 重算后写回两列——不另算一套哈希，否则日志与真实绑定键对不上。
// 只改这两列；可重复执行（只处理 session_fp 为空的记录）。
package main

import (
	"encoding/json"
	"flag"
	"log"

	"aiapigo/internal/app"
)

func main() {
	root := flag.String("root", "/www/wwwroot/api.yiqion.cn", "项目根目录")
	dry := flag.Bool("dry-run", false, "只统计不写库")
	limit := flag.Int("limit", 0, "最多处理多少条（0=全部）")
	flag.Parse()

	a, err := app.New(*root)
	if err != nil {
		log.Fatalf("初始化失败: %v", err)
	}
	var lastID, scanned, filled, noBody, failed int
	const batch = 200
	for {
		rows, err := a.DB.Query(
			`SELECT id, payload_path FROM request_logs
			 WHERE payload_path IS NOT NULL AND payload_path <> ''
			   AND (session_fp IS NULL OR session_fp = '')
			   AND id > ? ORDER BY id LIMIT ?`, lastID, batch)
		if err != nil {
			log.Fatalf("查询失败: %v", err)
		}
		if len(rows) == 0 {
			break
		}
		stop := false
		for _, row := range rows {
			if *limit > 0 && scanned >= *limit {
				stop = true
				break
			}
			scanned++
			lastID = intOf(row["id"])
			fp, msgN := fingerprintOf(a, strOf(row["payload_path"]))
			if fp == "" {
				noBody++
				continue
			}
			if !*dry {
				if _, _, err := a.DB.Exec(
					"UPDATE request_logs SET session_fp = ?, session_msg_count = ? WHERE id = ?",
					fp, msgN, lastID); err != nil {
					failed++
					log.Printf("id=%d 写失败: %v", lastID, err)
					continue
				}
			}
			filled++
		}
		log.Printf("进度: 扫 %d / 回填 %d / 无会话 %d / 失败 %d（last_id=%d）",
			scanned, filled, noBody, failed, lastID)
		if stop {
			break
		}
	}
	log.Printf("完成: 扫描 %d，回填 %d，无会话跳过 %d，写失败 %d（dry-run=%v）",
		scanned, filled, noBody, failed, *dry)
}

// fingerprintOf 读回历史载荷并用线上同一套逻辑重算会话指纹
func fingerprintOf(a *app.App, payloadPath string) (string, int) {
	if payloadPath == "" {
		return "", 0
	}
	p := a.PayloadRead(payloadPath)
	if p == nil {
		return "", 0
	}
	raw, _ := p["request_body"].(string)
	if raw == "" {
		return "", 0
	}
	var body map[string]any
	if json.Unmarshal([]byte(raw), &body) != nil || body == nil {
		return "", 0
	}
	// 头信息历史未保存，按空头算：指纹只依赖显式头与 body，
	// 没有头时退化为内容指纹，与当时线上走的同一条分支。
	return app.SessionFingerprint(nil, body), app.MessageCountOf(body)
}

func intOf(v any) int {
	switch n := v.(type) {
	case int64:
		return int(n)
	case int:
		return n
	case float64:
		return int(n)
	case []byte:
		return app.AtoiSafe(string(n))
	case string:
		return app.AtoiSafe(n)
	}
	return 0
}

func strOf(v any) string {
	if b, ok := v.([]byte); ok {
		return string(b)
	}
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}
