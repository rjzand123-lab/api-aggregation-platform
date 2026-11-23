// 复读熔断的可调参数（后台 settings 驱动）
//
// 为什么单独成文件：检测算法（repetition.go）是纯函数、与配置无关；
// 参数读取涉及时段性配置与合法性夹紧，属于另一类职责。混在一起会让
// 算法文件既管检测又管配置解析。
package app

// RepetitionConfig 复读检测的可调参数
//
// 为什么要可调：误伤与漏检的平衡高度依赖模型与业务场景。
//   - 小模型容易复读，阈值可调低（如 trigger=4）及时截断，省额度
//   - 输出代码/表格的密钥容易误伤（合法的重复结构），可调高（如 trigger=10）
//
// 所以不写死在代码里，交给后台按需调整，改完立即生效（下次流式请求即读新值）。
type RepetitionConfig struct {
	// Window 滚动窗口字符数
	Window int
	// UnitMin 候选重复单元最短长度
	UnitMin int
	// UnitMax 候选重复单元最长长度
	UnitMax int
	// Trigger 连续重复次数达到该值即判定复读
	Trigger int
}

// DefaultRepetitionConfig 默认参数（与历史常量一致，行为不变）
func DefaultRepetitionConfig() RepetitionConfig {
	return RepetitionConfig{
		Window:  RepetitionWindow,
		UnitMin: RepetitionUnitMin,
		UnitMax: RepetitionUnitMax,
		Trigger: RepetitionTrigger,
	}
}

// RepetitionConfigFromSettings 从全局 settings 读取复读检测参数
//
// 缺省项回落到默认值；数值做合法性夹紧，避免后台填错导致检测完全失效
// （例如 Window=0 会让窗口永远为空、Trigger=0 会每次输出都判复读）。
func (a *App) RepetitionConfig() RepetitionConfig {
	cfg := DefaultRepetitionConfig()

	if v := a.SettingInt("rep_window", 0); v > 0 {
		// 窗口太小检测不出来，太大占用内存且反应迟钝：夹在 100~4000
		if v < 100 {
			v = 100
		}
		if v > 4000 {
			v = 4000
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
		// 阈值 1 等于「任何重复都截断」，会把正常文本也砍掉：至少 3
		if v < 3 {
			v = 3
		}
		if v > 100 {
			v = 100
		}
		cfg.Trigger = v
	}
	return cfg
}

// RepCfgFor 按密钥开关返回复读检测参数
//
// 返回 nil 表示该密钥未开启熔断（不要挂载检测器）。
// 开启时返回指向当前后台设置参数的指针——改设置后下次请求即生效，
// 不需要重启进程（这正是把参数从编译期常量改成运行时读取的目的）。
func (a *App) RepCfgFor(key map[string]any) *RepetitionConfig {
	if !RepDetectEnabled(key) {
		return nil
	}
	cfg := a.RepetitionConfig()
	return &cfg
}
