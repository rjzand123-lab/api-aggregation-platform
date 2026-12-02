// 复读检测的可调参数（后台 settings 驱动）
//
// 为什么单独成文件：检测算法（repetition_run.go / repetition_detect.go）是
// 纯函数、与配置无关；参数读取涉及时段性配置与合法性夹紧，属于另一类职责。
//
// 2026-12-02 改判据：参数从「重复次数」换成「连续重复的字符总长度」。
// 旧四参数（rep_window/rep_unit_min/rep_unit_max/rep_trigger）保留键名，
// 但 rep_trigger 的含义变了——现在它表示「连续重复多少字符算死循环」，
// 不再是「重复几次」。键名不变是为了让存量配置平滑过渡，不需要数据迁移。
package app

// 连续重复检测的默认参数
//
// 取值依据（2026-12-02 实测，见 repetition_run.go 文件头）：
//   - Window 4000：必须远大于 MinRun，否则死循环累积不到阈值就被窗口截断
//   - UnitMax 60：覆盖「好，这么做。」(6 字符) 到英文整句 (14+ 字符) 的循环
//   - MinRun 300：正常输出连续重复恒为 0，死循环在 300 字符处被抓到
const (
	// RepeatRunWindow 滚动窗口保留的字符数
	RepeatRunWindow = 4000
	// RepeatRunUnitMin 候选重复单元的最短长度（字符）
	RepeatRunUnitMin = 2
	// RepeatRunUnitMax 候选重复单元的最长长度（字符）
	RepeatRunUnitMax = 60
	// RepeatRunMinRun 连续重复覆盖多少字符即判定死循环
	RepeatRunMinRun = 300
)

// DefaultRunConfig 默认参数
func DefaultRunConfig() RunConfig {
	return RunConfig{
		Window:  RepeatRunWindow,
		UnitMin: RepeatRunUnitMin,
		UnitMax: RepeatRunUnitMax,
		MinRun:  RepeatRunMinRun,
	}
}

// RunConfigFromSettings 从全局 settings 读取检测参数
//
// 缺省项回落到默认值；数值做合法性夹紧，避免后台填错导致检测完全失效：
//   - Window 太小 → 死循环累积不到阈值，永远触发不了
//   - MinRun 太小 → 正常输出被误伤
//
// 键名沿用旧的 rep_* 系列（rep_trigger 现在表示「连续重复字符数」），
// 让存量后台配置平滑过渡，无需数据迁移。
func (a *App) RunConfigFromSettings() RunConfig {
	cfg := DefaultRunConfig()

	if v := a.SettingInt("rep_window", 0); v > 0 {
		// 窗口太小检测不出来（死循环还没累积到阈值就被截断），太大占内存
		if v < 600 {
			v = 600
		}
		if v > 20000 {
			v = 20000
		}
		cfg.Window = v
	}
	if v := a.SettingInt("rep_unit_min", 0); v > 0 {
		if v < 1 {
			v = 1
		}
		if v > 20 {
			v = 20
		}
		cfg.UnitMin = v
	}
	if v := a.SettingInt("rep_unit_max", 0); v > 0 {
		if v < cfg.UnitMin {
			v = cfg.UnitMin
		}
		if v > 200 {
			v = 200
		}
		cfg.UnitMax = v
	}
	if v := a.SettingInt("rep_trigger", 0); v > 0 {
		// 阈值 1 等于「任何重复都截断」，会把正常文本砍掉：至少 100 字符
		if v < 100 {
			v = 100
		}
		if v > 5000 {
			v = 5000
		}
		cfg.MinRun = v
	}
	// 窗口必须能容下「阈值 + 一个单元」，否则永远触发不了。
	// 用户把 MinRun 调到 5000 而窗口只有 4000 时，这里自动放大窗口。
	if need := cfg.MinRun + cfg.UnitMax; cfg.Window < need {
		cfg.Window = need
	}
	return cfg
}

// RepCfgFor 按密钥开关返回检测参数
//
// 返回 nil 表示该密钥未开启熔断（不要挂载检测器）。
// 开启时返回当前后台参数——改设置后下次请求即生效，不需要重启进程。
func (a *App) RepCfgFor(key map[string]any) *RunConfig {
	if !RepDetectEnabled(key) {
		return nil
	}
	cfg := a.RunConfigFromSettings()
	return &cfg
}
