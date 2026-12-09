package app

import (
	"path/filepath"
	"sync"

	"aiapigo/internal/risk"
)

// riskAnalyzerOnce 保证最小 App（大量单元测试直接构造 &App{}）也有可用
// 的纯规则分析器。模型文件只在完整 App 且配置了站点根目录时尝试加载。
var riskAnalyzerOnce sync.Once
var fallbackRiskAnalyzer *risk.Analyzer

func (a *App) RiskAnalyzer() *risk.Analyzer {
	if a != nil && a.risk != nil {
		return a.risk
	}
	riskAnalyzerOnce.Do(func() { fallbackRiskAnalyzer = risk.NewAnalyzer(nil) })
	return fallbackRiskAnalyzer
}

// InitRiskModel 启动时显式加载已审核模型。加载失败保留规则模型并返回错误，
// 由启动日志报告；绝不让一个坏 JSON 阻断代理服务。
func (a *App) InitRiskModel() error {
	if a == nil {
		return nil
	}
	a.risk = risk.NewAnalyzer(nil)
	if a.Cfg == nil || a.Cfg.Root == "" {
		return nil
	}
	path := filepath.Join(a.Cfg.Root, "runtime", "risk", "model.json")
	m, err := risk.LoadModelFile(path)
	if err != nil {
		return err
	}
	if !a.risk.Models.Swap(m) {
		return fmtError("risk model validation failed")
	}
	return nil
}

// ReloadRiskModel 供受控管理接口热加载；调用方必须已通过管理员鉴权。
func (a *App) ReloadRiskModel() error { return a.InitRiskModel() }

func (a *App) RiskModelVersion() string { return a.RiskAnalyzer().Models.Model().Version }
