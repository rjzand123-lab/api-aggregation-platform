package risk

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// 训练与评估：只在已核验样本上拟合三个独立的二分类器。
//
// 三条不可妥协的约束：
//  1. 按 source_group 分组切分。同一条攻击的变体若跨 train/test，指标会虚高，
//     那不是模型有效，是记忆了原文。
//  2. 阈值只在 validation 上选，test 只用来报告一次。反复用 test 调参等于
//     把 test 变成训练集。
//  3. 小样本或单类缺失时直接报错，不产出可上线模型。62 条样本训练不出
//     可信的统计模型，这是数据事实，不是实现缺陷。
const (
	// TrainMinPerClass 每类每个 split 至少需要的正负样本数（下限，不是充分条件）。
	TrainMinPerClass = 8
	// TrainL2 正则强度，抑制小样本过拟合。
	TrainL2 = 0.05
)

// TrainRow 一条已核验样本。只使用 Text/Category/Action/SourceGroup/Split。
type TrainRow struct {
	ID              string `json:"id"`
	Text            string `json:"text"`
	Category        string `json:"category"`
	ExpectedAction  string `json:"expected_action"`
	SourceGroup     string `json:"source_group"`
	Split           string `json:"split"`
	LabelConfidence string `json:"label_confidence"`
}

// TrainSummary 训练与评估的可审阅摘要。不含原文。
type TrainSummary struct {
	Version         string                  `json:"version"`
	Rows            int                     `json:"rows"`
	Excluded        int                     `json:"excluded"`
	Groups          int                     `json:"groups"`
	PerCategory     map[string]TrainMetrics `json:"per_category"`
	BlockThreshold  map[string]float64      `json:"block_threshold"`
	ReviewThreshold map[string]float64      `json:"review_threshold"`
	Trained         bool                    `json:"trained"`
	Notes           []string                `json:"notes,omitempty"`
}

// TrainMetrics 一个 split 上的混淆矩阵。
type TrainMetrics struct {
	Train             Metrics `json:"train"`
	Validation        Metrics `json:"validation"`
	Test              Metrics `json:"test"`
	ValidationSamples int     `json:"validation_samples"`
	TestSamples       int     `json:"test_samples"`
}

// ReadRows 读取 JSONL 样本，只保留 label_confidence 为 verified 或空的记录。
func ReadRows(path string) ([]TrainRow, int, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	var rows []TrainRow
	excluded := 0
	for {
		var r TrainRow
		if err := dec.Decode(&r); err != nil {
			if err.Error() == "EOF" {
				break
			}
			return nil, excluded, err
		}
		lc := strings.ToLower(strings.TrimSpace(r.LabelConfidence))
		if lc != "" && lc != "verified" {
			excluded++
			continue
		}
		if strings.TrimSpace(r.Text) == "" || strings.TrimSpace(r.SourceGroup) == "" {
			excluded++
			continue
		}
		rows = append(rows, r)
	}
	return rows, excluded, nil
}

// rowsDigest 只依赖样本内容与顺序，供版本号使用。
func rowsDigest(rows []TrainRow) string {
	var b strings.Builder
	for _, r := range rows {
		b.WriteString(r.ID)
		b.WriteByte(0)
		b.WriteString(r.Category)
		b.WriteByte(0)
		b.WriteString(r.ExpectedAction)
		b.WriteByte(0)
		b.WriteString(r.SourceGroup)
		b.WriteByte(0)
		b.WriteString(r.Split)
		b.WriteByte(0)
		b.WriteString(r.Text)
		b.WriteByte('\n')
	}
	return b.String()
}

// Train 训练并评估。返回 nil 模型表示样本不足，调用方必须保留规则模型。
func Train(rows []TrainRow, outPath string) (*Model, *TrainSummary, error) {
	groups := map[string]bool{}
	for _, r := range rows {
		groups[r.SourceGroup] = true
	}
	sum := &TrainSummary{
		Rows: len(rows), Groups: len(groups),
		PerCategory:    map[string]TrainMetrics{},
		BlockThreshold: map[string]float64{}, ReviewThreshold: map[string]float64{},
	}
	// 版本号取自样本内容哈希而不是时间：同一份数据必须得到同一个模型，
	// 否则「回滚到上一版」无法用版本号判断是否真的不同。
	digest := sha256.Sum256([]byte(rowsDigest(rows)))
	m := &Model{Version: "stat-v1-" + hex.EncodeToString(digest[:])[:12],
		FeatureVersion: DefaultModel().FeatureVersion, Categories: map[string]CategoryModel{},
		Training: map[string]any{"rows": len(rows), "groups": len(groups), "l2": TrainL2}}

	for _, cat := range []Category{CategoryJailbreak, CategoryIllegal, CategoryRomance} {
		tr, va, te, err := splitByGroup(rows, string(cat))
		if err != nil {
			sum.Notes = append(sum.Notes, string(cat)+": "+err.Error())
			continue
		}
		w, err := fit(tr, string(cat))
		if err != nil {
			sum.Notes = append(sum.Notes, string(cat)+": "+err.Error())
			continue
		}
		block, review, err := pickThresholds(w, va)
		if err != nil {
			sum.Notes = append(sum.Notes, string(cat)+": "+err.Error())
			continue
		}
		cm := CategoryModel{Weights: w, Trained: true,
			BlockThreshold: block, ReviewThreshold: review,
			Validation: evaluate(w, va, block)}
		m.Categories[string(cat)] = cm
		sum.PerCategory[string(cat)] = TrainMetrics{
			Train: evaluate(w, tr, block), Validation: cm.Validation,
			Test: evaluate(w, te, block), ValidationSamples: len(va), TestSamples: len(te),
		}
		sum.BlockThreshold[string(cat)] = block
		sum.ReviewThreshold[string(cat)] = review
	}
	if len(m.Categories) == 0 {
		return nil, sum, fmt.Errorf("没有任何类别满足训练条件（每类至少 %d 正负样本且三个 split 均非空）", TrainMinPerClass)
	}
	sum.Trained = true
	if outPath != "" {
		if err := writeAtomic(outPath, m); err != nil {
			return nil, sum, err
		}
	}
	return m, sum, nil
}
