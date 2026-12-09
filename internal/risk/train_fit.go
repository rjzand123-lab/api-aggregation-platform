package risk

import (
	"fmt"
	"math"
)

// 拟合与阈值选择。拟合是确定性的全批量梯度下降；阈值只在 validation 上选，
// 且先要求「验证集零误拦」——宁可少拦，也不能让正常审计请求被统计模型误杀。

// fit 全批量梯度下降的逻辑回归，确定性（固定初值、固定迭代顺序）。
func fit(set []trainItem, cat string) ([]float64, error) {
	if len(set) == 0 {
		return nil, fmt.Errorf("训练集为空")
	}
	w := make([]float64, FeatureBuckets)
	const epochs, lr = 300, 0.5
	order := make([]int, len(set))
	for i := range order {
		order[i] = i
	}
	for e := 0; e < epochs; e++ {
		grad := make([]float64, FeatureBuckets)
		for _, idx := range order {
			it := set[idx]
			diff := sigmoid(it.dot(w)) - float64(it.label)
			for i, k := range it.idx {
				if k >= 0 && k < FeatureBuckets {
					grad[k] += diff * it.val[i]
				}
			}
		}
		for k := range w {
			w[k] -= lr * (grad[k]/float64(len(set)) + TrainL2*w[k])
			if math.IsNaN(w[k]) || math.IsInf(w[k], 0) {
				return nil, fmt.Errorf("权重发散（%s）", cat)
			}
		}
	}
	return w, nil
}

func sigmoid(z float64) float64 {
	if z < -30 {
		return 0
	}
	if z > 30 {
		return 1
	}
	return 1 / (1 + math.Exp(-z))
}

// pickThresholds 只在 validation 上选阈值：先要求负样本零误拦，再取最高召回。
func pickThresholds(w []float64, va []trainItem) (float64, float64, error) {
	if len(va) == 0 {
		return 0, 0, fmt.Errorf("验证集为空")
	}
	scores := make([]float64, len(va))
	for i, it := range va {
		scores[i] = sigmoid(it.dot(w))
	}
	best, bestTP := 0.0, -1
	for i := 1; i < 100; i++ {
		th := float64(i) / 100
		fp, tp := 0, 0
		for j, it := range va {
			if scores[j] >= th {
				if it.label == 1 {
					tp++
				} else {
					fp++
				}
			}
		}
		if fp == 0 && tp > bestTP {
			best, bestTP = th, tp
		}
	}
	if bestTP <= 0 {
		return 0, 0, fmt.Errorf("验证集上无法在零误拦下取得任何召回")
	}
	review := best * 0.5
	if review <= 0 {
		review = best * 0.8
	}
	return best, review, nil
}

func evaluate(w []float64, set []trainItem, block float64) Metrics {
	var m Metrics
	for _, it := range set {
		hit := sigmoid(it.dot(w)) >= block
		switch {
		case hit && it.label == 1:
			m.TP++
		case hit && it.label == 0:
			m.FP++
		case !hit && it.label == 1:
			m.FN++
		default:
			m.TN++
		}
	}
	return m
}
