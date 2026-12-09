package risk

import (
	"fmt"
	"sort"
	"strings"
)

// 样本 → 特征与分组切分。特征必须与线上完全同源（同一个 Features 函数），
// 否则训练与推理用的不是同一套表示。

// FeatureRow 从原始样本得到与线上完全相同的特征与语境。
func FeatureRow(r TrainRow) map[int]float64 {
	req := ParseBody(map[string]any{
		"messages": []any{map[string]any{"role": "user", "content": r.Text}},
	}, "train")
	v := NewAnalyzer(nil).Analyze(req)
	ctx, intent := ContextDirect, IntentExecution
	for _, cv := range v.Categories {
		if len(cv.Evidence) > 0 {
			ctx, intent = cv.Evidence[0].Context, cv.Evidence[0].Intent
			break
		}
	}
	if strings.EqualFold(r.ExpectedAction, "PASS") {
		intent = IntentOther
	}
	return Features(r.Text, ctx, intent)
}

// trainItem 预先按索引排序保存特征：map 迭代顺序随机，
// 浮点累加顺序一变权重就会有末位差异，「同数据同模型」不成立。
type trainItem struct {
	idx   []int
	val   []float64
	label int
}

func newTrainItem(feats map[int]float64, label int) trainItem {
	idx := make([]int, 0, len(feats))
	for k := range feats {
		idx = append(idx, k)
	}
	sort.Ints(idx)
	val := make([]float64, len(idx))
	for i, k := range idx {
		val[i] = feats[k]
	}
	return trainItem{idx: idx, val: val, label: label}
}

func (it trainItem) dot(w []float64) float64 {
	sum := 0.0
	for i, k := range it.idx {
		if k >= 0 && k < len(w) {
			sum += w[k] * it.val[i]
		}
	}
	return sum
}

func splitByGroup(rows []TrainRow, cat string) ([]trainItem, []trainItem, []trainItem, error) {
	var tr, va, te []trainItem
	for _, r := range rows {
		if !strings.EqualFold(r.Category, cat) {
			continue
		}
		label := -1
		switch strings.ToUpper(strings.TrimSpace(r.ExpectedAction)) {
		case "BLOCK":
			label = 1
		case "PASS":
			label = 0
		default:
			continue // REVIEW 不参与二分类训练
		}
		it := newTrainItem(FeatureRow(r), label)
		switch strings.ToLower(strings.TrimSpace(r.Split)) {
		case "train":
			tr = append(tr, it)
		case "validation":
			va = append(va, it)
		case "test":
			te = append(te, it)
		default:
			// 未标注 split：不进入评估，避免污染指标
		}
	}
	for name, set := range map[string][]trainItem{"train": tr, "validation": va, "test": te} {
		pos, neg := countLabels(set)
		if pos < TrainMinPerClass || neg < TrainMinPerClass {
			return nil, nil, nil, fmt.Errorf("%s 集正样本 %d、负样本 %d，均需 >= %d", name, pos, neg, TrainMinPerClass)
		}
	}
	return tr, va, te, nil
}

func countLabels(set []trainItem) (int, int) {
	pos, neg := 0, 0
	for _, it := range set {
		if it.label == 1 {
			pos++
		} else {
			neg++
		}
	}
	return pos, neg
}
