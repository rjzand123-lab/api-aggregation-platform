// 注册表驱动的配置读取：按规格做默认值与合法范围校验。
package app

import (
	"strings"

	"aiapigo/internal/config"
)

// SettingIntBounded 读整型配置并按注册表校验范围，越界/非法回退默认值；未注册键返回 0
func (a *App) SettingIntBounded(key string) int {
	spec, ok := config.SpecOf(key)
	if !ok || spec.Kind != "int" {
		return 0
	}
	raw := a.SettingGet(key, "")
	n, _ := config.ParseSpecInt(spec, raw)
	return n
}

// SettingBool 读布尔配置，非法/空值回退注册表默认值；未注册键返回 false
func (a *App) SettingBool(key string) bool {
	spec, ok := config.SpecOf(key)
	if !ok || spec.Kind != "bool" {
		return false
	}
	raw := strings.ToLower(strings.TrimSpace(a.SettingGet(key, "")))
	switch raw {
	case "1", "true", "on", "yes":
		return true
	case "0", "false", "off", "no":
		return false
	}
	def := strings.ToLower(strings.TrimSpace(spec.Default))
	return def == "1" || def == "true"
}
