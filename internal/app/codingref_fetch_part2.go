// 本文件由 codingref_fetch.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"errors"
	"strings"
	"time"
)

// RunCodingRefUpdate 执行一次标注（对应 fetch-coding-ref.php 主流程）
func (a *App) RunCodingRefUpdate() (RefUpdateResult, error) {
	var res RefUpdateResult
	catalog := FetchOpenRouterCatalog()
	if catalog == nil {
		return res, errors.New("OpenRouter 目录拉取失败（HTTP 非 2xx 或无 data）")
	}
	res.CatalogSize = len(catalog)
	threshold := a.CodingRefThreshold()
	targets := a.CollectModelsForRef()
	res.Targets = len(targets)
	today := a.Now().Format("2006-01-02")

	for _, t := range targets {
		orID := ORFindModel(t.Model, catalog)
		if orID == "" {
			continue // 目录中没有该模型 → 不动
		}
		res.Matched++
		entry := catalog[orID]
		sig := RefScoreCombined(entry.Desc, entry.CodingIndex, entry.CodeElo)
		if sig.Score <= 0 {
			continue // 无编程信号 → 不动
		}
		note := sig.Note + "（OpenRouter 官方目录 " + today + "）"

		// 查既有行：人工覆盖过则只更新信号分，不覆盖人工值
		row, err := a.DB.QueryRow(
			"SELECT coding_ref, coding_ref_note, coding_manual FROM model_meta WHERE source_id = ? AND model_id = ?",
			t.SID, t.Model)
		if err == nil && row != nil {
			manual := intOf(row, "coding_manual") == 1 ||
				(strOf(row, "coding_ref_note") != "" &&
					!strings.Contains(strOf(row, "coding_ref_note"), "OpenRouter 官方目录"))
			if manual {
				a.DB.Exec(
					"UPDATE model_meta SET coding_ref_note = ?, coding_ref_at = NOW() WHERE source_id = ? AND model_id = ?",
					note, t.SID, t.Model)
				res.Changed++
				continue
			}
		}

		// 自动标注：参考分 ≥ 阈值 → 自动勾「编程」
		autoCoding := 0
		if sig.Score >= threshold {
			autoCoding = 1
		}
		_, _, err = a.DB.Exec(
			`INSERT INTO model_meta (source_id, model_id, coding_ref, coding_ref_note, coding_ref_at, coding)
			 VALUES (?, ?, ?, ?, NOW(), ?)
			 ON DUPLICATE KEY UPDATE coding_ref = VALUES(coding_ref), coding_ref_note = VALUES(coding_ref_note),
			                         coding_ref_at = NOW(), coding = VALUES(coding)`,
			t.SID, t.Model, sig.Score, note, autoCoding)
		if err != nil {
			res.Skipped++
			continue
		}
		res.Changed++
	}
	// 写库成功后失效缓存：编码参考分/coding 标记都进 ModelMetaAll
	if res.Changed > 0 {
		a.ModelMetaInvalidate()
	}
	return res, nil
}

var _ = time.Now
