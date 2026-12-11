// Trae 专属的速度策略：低思考档位偏好（首响应等待上限见 upstream.go）。
package app

import "strings"

// SettingTraePreferLightEffort 客户端要求 low/minimal 时是否优先发 light。
//
// 它表达的是「客户端要低思考时尽量给低档位」，不是「无视模型能力硬发 light」：
// light 只在模型声明的可用档位里确实存在时才采用，否则退回声明内的最低档。
// 默认开启，后台可关掉（关掉后完全走声明/静态映射）。
const SettingTraePreferLightEffort = "trae_prefer_light_effort"

// traeLightPreference 返回客户端是否表达了「低思考」意图。
func traeLightPreference(canon string, enabled bool) bool {
	if !enabled {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(canon)) {
	// "off" 也走这条：Trae 关不掉思考（实测见 trae.go 的 traeEffortLevel），
	// 能做的只是给最低档 light。放在这里而不是让调用方特判，是因为
	// 「关不掉时退到最低档」与「用户要低思考」在线上是同一个动作。
	case "off", "none", "low", "minimal", "min", "minimum":
		return true
	default:
		return false
	}
}

// traeForcedLight 决定是否跳过声明映射、直接发 light。
//
// ## 为什么必须看 available（2026-12-11 实测纠正）
//
// 此前这里在查能力表之前就返回 light，理由是「Trae 实际接受范围大于 IDE 快照」。
// 实测证伪：deepseek-v4-flash 只声明 high/extra_high，发 light 的思考 token
// 中位数 181（8 次采样），比 high 的 166 还高；而随便写的 bogus_level 同样不报错，
// 说明上游对不认识的档位是静默忽略——发声明外的档位等于没发，用户选 low
// 反而拿不到声明里的最低档 high。
//
// 因此判据改成：available 里确实有 light 才强制；available 为空（模型没有档位
// 声明，无从判断能力）时保持旧行为发 light，这是兼容性要求，不是遗留 bug。
func traeForcedLight(requested *string, available []string, enabled bool) (string, bool) {
	if requested == nil || !traeLightPreference(*requested, enabled) {
		return "", false
	}
	if len(available) == 0 {
		return "light", true
	}
	for _, v := range available {
		if v == "light" {
			return "light", true
		}
	}
	return "", false
}

func (a *App) traePreferLightEffort() bool {
	return a.SettingInt(SettingTraePreferLightEffort, 1) != 0
}
