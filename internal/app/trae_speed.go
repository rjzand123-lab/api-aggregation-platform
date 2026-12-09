// Trae 专属的速度策略：低思考档位偏好（首响应等待上限见 upstream.go）。
package app

import "strings"

// SettingTraePreferLightEffort 客户端要求 low/minimal 时是否直接发 light。
// 2026-12-09 直连实测 light/low 均返回 200；此前能力表只声明 high/extra_high，
// 导致用户选 low 却被就近抬到 high。默认开启，后台可退回旧映射。
const SettingTraePreferLightEffort = "trae_prefer_light_effort"

// traeLightPreference 返回是否应把低强度请求固定为 light。
// available 只用于确认上游能力表确实包含 light；声明未知时也允许发送，
// 因为 Trae 的实际接受范围大于 IDE 快照中的展示选项（已实测）。
func traeLightPreference(canon string, enabled bool) bool {
	if !enabled {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(canon)) {
	case "low", "minimal", "min":
		return true
	default:
		return false
	}
}

// traeForcedLight 在读取能力表之前确定低思考档，避免声明中的 high 再把它抬回去。
func traeForcedLight(requested *string, enabled bool) (string, bool) {
	if requested == nil || !traeLightPreference(*requested, enabled) {
		return "", false
	}
	return "light", true
}

func (a *App) traePreferLightEffort() bool {
	return a.SettingInt(SettingTraePreferLightEffort, 1) != 0
}
