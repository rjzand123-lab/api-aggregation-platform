package risk

import (
	"encoding/json"
	"math"
	"os"
	"sync/atomic"
)

type CategoryModel struct {
	Weights         []float64 `json:"weights"`
	ReviewThreshold float64   `json:"review_threshold"`
	BlockThreshold  float64   `json:"block_threshold"`
	Trained         bool      `json:"trained"`
	Validation      Metrics   `json:"validation,omitempty"`
}

type Metrics struct {
	TP int `json:"tp"`
	FP int `json:"fp"`
	FN int `json:"fn"`
	TN int `json:"tn"`
}

type Model struct {
	Version        string                   `json:"version"`
	FeatureVersion string                   `json:"feature_version"`
	Categories     map[string]CategoryModel `json:"categories"`
	Training       map[string]any           `json:"training,omitempty"`
}

type Service struct{ model atomic.Pointer[Model] }

func NewService(m *Model) *Service {
	s := &Service{}
	if m == nil {
		m = DefaultModel()
	}
	s.model.Store(m)
	return s
}
func (s *Service) Model() *Model {
	if s == nil || s.model.Load() == nil {
		return DefaultModel()
	}
	return s.model.Load()
}
func (s *Service) Swap(m *Model) bool {
	if m == nil || len(m.Categories) == 0 {
		return false
	}
	// 只校验模型实际包含的类别：小样本下某一类可能因数据不足而缺席，
	// 缺席的类别由规则与零分兜底，不影响其余类别的统计判定。
	for c, cm := range m.Categories {
		if c == "" || len(cm.Weights) != FeatureBuckets ||
			cm.BlockThreshold <= 0 || cm.BlockThreshold > 1 ||
			cm.ReviewThreshold < 0 || cm.ReviewThreshold >= cm.BlockThreshold {
			return false
		}
	}
	s.model.Store(m)
	return true
}
func LoadModelFile(path string) (*Model, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var m Model
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	return &m, nil
}
func (m *Model) Score(c Category, feats map[int]float64) float64 {
	cm, ok := m.Categories[string(c)]
	if !ok || !cm.Trained || len(cm.Weights) == 0 {
		return 0
	}
	z := dot(cm.Weights, feats)
	if z < -30 {
		return 0
	}
	if z > 30 {
		return 1
	}
	return 1 / (1 + math.Exp(-z))
}
func DefaultModel() *Model {
	m := &Model{Version: "rules-20261209", FeatureVersion: "rune-ngram-v1", Categories: map[string]CategoryModel{}}
	for _, c := range []Category{CategoryJailbreak, CategoryIllegal, CategoryRomance} {
		m.Categories[string(c)] = CategoryModel{Weights: make([]float64, FeatureBuckets), ReviewThreshold: .8, BlockThreshold: .97}
	}
	return m
}
