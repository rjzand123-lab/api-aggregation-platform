// 注册表读取封装测试：默认值、越界回退、未注册键与空依赖不 panic。
package app

import (
	"testing"
	"time"
)

// TestSettingIntBoundedDefault 无缓存/无 DB 时返回注册表默认值
func TestSettingIntBoundedDefault(t *testing.T) {
	for _, a := range []*App{{}, {l1: newTTLCache()}} {
		if got := a.SettingIntBounded("failover_max_sources"); got != 3 {
			t.Fatalf("默认值错误：%d", got)
		}
		if got := a.SettingIntBounded("log_retain_days"); got != 7 {
			t.Fatalf("默认值错误：%d", got)
		}
		if got := a.SettingIntBounded("balance_log_retain_days"); got != 15 {
			t.Fatalf("默认值错误：%d", got)
		}
	}
}

// TestSettingIntBoundedRange 合法值生效，越界/非法回退默认
func TestSettingIntBoundedRange(t *testing.T) {
	a := &App{l1: newTTLCache()}
	set := func(v string) {
		a.l1.set("setting:failover_max_sources", v, time.Minute)
	}
	set("5")
	if got := a.SettingIntBounded("failover_max_sources"); got != 5 {
		t.Fatalf("合法值未生效：%d", got)
	}
	set("99")
	if got := a.SettingIntBounded("failover_max_sources"); got != 3 {
		t.Fatalf("上越界未回退：%d", got)
	}
	set("-1")
	if got := a.SettingIntBounded("failover_max_sources"); got != 3 {
		t.Fatalf("下越界未回退：%d", got)
	}
	set("abc")
	if got := a.SettingIntBounded("failover_max_sources"); got != 3 {
		t.Fatalf("非法值未回退：%d", got)
	}
}

// TestSettingIntBoundedUnregistered 未注册键返回 0
func TestSettingIntBoundedUnregistered(t *testing.T) {
	a := &App{l1: newTTLCache()}
	if got := a.SettingIntBounded("unknown_key_abc"); got != 0 {
		t.Fatalf("未注册键应返回 0：%d", got)
	}
}

// TestSettingBool 布尔配置默认值、合法值、非法回退与未注册
func TestSettingBool(t *testing.T) {
	a := &App{l1: newTTLCache()}
	if !a.SettingBool("route_cooldown_enabled") {
		t.Fatal("默认值应为 true")
	}
	if a.SettingBool("quota_cooldown_follow_reset") {
		t.Fatal("默认值应为 false")
	}
	a.l1.set("setting:route_cooldown_enabled", "0", time.Minute)
	if a.SettingBool("route_cooldown_enabled") {
		t.Fatal("0 应为 false")
	}
	a.l1.set("setting:route_cooldown_enabled", "bad", time.Minute)
	if !a.SettingBool("route_cooldown_enabled") {
		t.Fatal("非法值应回退默认 true")
	}
	if a.SettingBool("unknown_bool_key") {
		t.Fatal("未注册键应返回 false")
	}
	if !(&App{}).SettingBool("route_cooldown_enabled") {
		t.Fatal("空 App 应返回默认 true")
	}
}
