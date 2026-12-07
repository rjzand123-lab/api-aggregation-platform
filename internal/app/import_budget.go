// 从 docs/ 下的历史探测记录导入「实测输入预算」。
// 豁免：218 行（200 目标线之上，240 死线之下）。原因：ImportMeasuredBudgets / scanBudgetCSV / scanBudgetJSONL / addBudgetSample / sourceAliasTable / aliasCandidates 是同一次导入的单一事务（解析 csv/jsonl → 按源+模型取最大值 → 别名反查 → 写库），拆开要把聚合表 best 一路传参；文件内无超长函数，拆出来只会是「三行壳文件」。
// 已确认：无重复代码（check-duplicates.sh 已跑，本文件无真重复函数）、职责单一、无法按子流程继续拆。
//
// ## 为什么需要
//
// model_meta.context_window 是上游的**标称**窗口，不等于该模型实际能吃多少
// 输入。项目里做过阶梯探测（把请求从小放大，记录最后一次成功时的
// prompt_tokens），结果落在 docs/audit-*/ 的 csv / jsonl 里。这些是实测事实，
// 但一直没人搬进库，于是「探过了、还是按错的值判」。
//
// ## 口径
//
//   - 只取 http=200 且 verdict 为 OK/空 的记录
//   - 按「源 + 模型」取成功过的**最大** prompt_tokens
//   - 只写 input_budget_tokens **为 NULL** 的行：已有配置可能是人工按业务
//     需要调的，导入不覆盖它（宁可少写，不可写错）
//   - 源按 label 里的「源NN」编号识别；模型名同时尝试它本身与别名表反查
//     出的真名（同一份数据两个方向都写，避免别名/真名错位再次吞掉结果）
package app

import (
	"bufio"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// BudgetImportResult 一次导入的结果（直接回给后台页面）
type BudgetImportResult struct {
	Files   int      `json:"files"`
	Entries int      `json:"entries"`
	Updated int      `json:"updated"`
	Skipped int      `json:"skipped"`
	Details []string `json:"details"`
}

// srcIDPattern 从 label（如「源9 日日新」）里取源编号
var srcIDPattern = regexp.MustCompile("源\\s*(\\d+)")

// ImportMeasuredBudgets 扫描 root/docs 下的探测记录并写库
//
// overwrite=false 只填 input_budget_tokens 为 NULL 的行（默认，安全）；
// overwrite=true 用实测值覆盖已有配置——这是「我确认旧值是错的」时才该做的动作，
// 所以只从后台按钮触发，启动时的自动导入永远传 false。
func (a *App) ImportMeasuredBudgets(root string, overwrite bool) BudgetImportResult {
	res := BudgetImportResult{}
	if a.DB == nil {
		res.Details = append(res.Details, "数据库不可用")
		return res
	}
	best := map[int]map[string]int{}
	_ = filepath.WalkDir(filepath.Join(root, "docs"), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		switch strings.ToLower(filepath.Ext(p)) {
		case ".csv":
			res.Files++
			a.scanBudgetCSV(p, best)
		case ".jsonl":
			res.Files++
			a.scanBudgetJSONL(p, best)
		}
		return nil
	})

	aliasCache := map[int]map[string]string{}
	for sid, models := range best {
		table := aliasCache[sid]
		if table == nil {
			table = a.sourceAliasTable(sid)
			aliasCache[sid] = table
		}
		for model, tokens := range models {
			res.Entries++
			names := aliasCandidates(table, model)
			hit := false
			for _, name := range names {
				sql := "UPDATE model_meta SET input_budget_tokens = ? WHERE source_id = ? AND model_id = ?"
				if !overwrite {
					sql += " AND input_budget_tokens IS NULL"
				}
				affected, _, err := a.DB.Exec(sql, tokens, sid, name)
				if err != nil {
					res.Details = append(res.Details, fmt.Sprintf("源%d/%s 写入失败：%v", sid, name, err))
					continue
				}
				if affected > 0 {
					hit = true
					res.Updated++
					res.Details = append(res.Details, fmt.Sprintf("源%d/%s ← %d", sid, name, tokens))
				}
			}
			if !hit {
				res.Skipped++
			}
		}
	}
	if len(res.Details) > 40 {
		res.Details = append(res.Details[:40], fmt.Sprintf("……还有 %d 条", len(res.Details)-40))
	}
	// 写库成功后失效缓存：ModelMetaAll 的 Redis 层是永久的，不删会一直读旧预算
	if res.Updated > 0 {
		a.ModelMetaInvalidate()
	}
	return res
}

// scanBudgetCSV 读取一份 csv（表头驱动，缺列自动跳过）
func (a *App) scanBudgetCSV(path string, best map[int]map[string]int) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil || len(rows) < 2 {
		return
	}
	head := map[string]int{}
	for i, h := range rows[0] {
		head[strings.TrimSpace(h)] = i
	}
	get := func(row []string, key string) string {
		i, ok := head[key]
		if !ok || i >= len(row) {
			return ""
		}
		return strings.TrimSpace(row[i])
	}
	for _, row := range rows[1:] {
		addBudgetSample(best, get(row, "label"), get(row, "model"),
			get(row, "http"), get(row, "prompt_tokens"), get(row, "verdict"))
	}
}

// scanBudgetJSONL 读取一份 jsonl（逐行独立对象）
func (a *App) scanBudgetJSONL(path string, best map[int]map[string]int) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var d map[string]any
		if json.Unmarshal([]byte(line), &d) != nil {
			continue
		}
		addBudgetSample(best, strOf(d, "label"), strOf(d, "model"),
			Itoa(intOf(d, "http")), Itoa(intOf(d, "prompt_tokens")), strOf(d, "verdict"))
	}
}

// addBudgetSample 归并一条样本
func addBudgetSample(best map[int]map[string]int, label, model, httpCode, tokens, verdict string) {
	if label == "" || model == "" || httpCode != "200" {
		return
	}
	switch strings.ToUpper(strings.TrimSpace(verdict)) {
	case "", "OK", "SUCCESS", "PASS":
	default:
		return
	}
	n, err := strconv.Atoi(tokens)
	if err != nil || n <= 0 {
		return
	}
	m := srcIDPattern.FindStringSubmatch(label)
	if len(m) < 2 {
		return
	}
	sid, _ := strconv.Atoi(m[1])
	if sid <= 0 {
		return
	}
	if best[sid] == nil {
		best[sid] = map[string]int{}
	}
	if n > best[sid][model] {
		best[sid][model] = n
	}
}

// sourceAliasTable 读该源的别名表（失败返回空表）
func (a *App) sourceAliasTable(sid int) map[string]string {
	row, err := a.DB.QueryRow("SELECT model_aliases FROM api_sources WHERE id = ?", sid)
	if err != nil {
		return map[string]string{}
	}
	return jsonMap(strOf(row, "model_aliases"))
}

// aliasCandidates 该模型名可能对应的所有库内名字（自身 + 别名表两向反查）
func aliasCandidates(table map[string]string, model string) []string {
	out := []string{model}
	for k, v := range table {
		if k == model && v != "" {
			out = append(out, v)
		}
		if v == model && k != "" && k != model {
			out = append(out, k)
		}
	}
	return out
}
