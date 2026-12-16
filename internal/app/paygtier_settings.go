// 按量付费档位百分比的后台配置。
//
// 与额度包档位倍率不是同一组数：本文件是「相对官方挂牌价」（0.60 = 官方六折），
// 额度包倍率是「相对按量价」。放 settings 使后台保存即生效、空设置回落出厂值。
package app

import "sync"

// 四个设置键（命名沿用 SettingKey 前缀约定）
const (
	SettingKeyPaygTierPct1 = "payg_tier_pct_1"
	SettingKeyPaygTierPct2 = "payg_tier_pct_2"
	SettingKeyPaygTierPct4 = "payg_tier_pct_4"
	SettingKeyPaygTierPct8 = "payg_tier_pct_8"
)

// 出厂百分比（相对官方价），下标 = 档位 0..3
var defaultPaygTierPct = [4]float64{0.60, 0.70, 0.75, 0.80}

var paygPctMu sync.RWMutex
var paygPctLoaded bool
var paygPctCache [4]float64

// PaygTierPct 某档位的按量付费百分比（相对官方挂牌价）
//
// 读取顺序：后台设置 → 出厂默认。越界/脏值一律回落出厂值，
// 因为这是直接乘在钱上的系数，宁可按原价也不能凭空多收。
func (a *App) PaygTierPct(tier int) float64 {
	if tier < 0 || tier > 3 {
		return 1
	}
	a.ensurePaygPctLoaded()
	paygPctMu.RLock()
	v := paygPctCache[tier]
	paygPctMu.RUnlock()
	if v > 0 && v <= 1 {
		return v
	}
	return defaultPaygTierPct[tier]
}

// ensurePaygPctLoaded 首次读取时从 settings 载入（进程内缓存）
//
// 不做 TTL：改价是低频操作，而每个请求都查一次 settings 会把热路径拖慢。
// 后台保存后调 ReloadPaygTierPct 立即生效（见 paygtier_reload.go）。
func (a *App) ensurePaygPctLoaded() {
	paygPctMu.RLock()
	if paygPctLoaded {
		paygPctMu.RUnlock()
		return
	}
	paygPctMu.RUnlock()
	paygPctMu.Lock()
	defer paygPctMu.Unlock()
	if paygPctLoaded {
		return
	}
	keys := [4]string{SettingKeyPaygTierPct1, SettingKeyPaygTierPct2, SettingKeyPaygTierPct4, SettingKeyPaygTierPct8}
	for i, k := range keys {
		v := a.planFloat(k, defaultPaygTierPct[i], 0.0001, 1)
		paygPctCache[i] = v
	}
	paygPctLoaded = true
}

// ReloadPaygTierPct 让本进程的档位百分比缓存失效（后台保存后调用）
func (a *App) ReloadPaygTierPct() {
	paygPctMu.Lock()
	paygPctLoaded = false
	paygPctMu.Unlock()
}

// PaygTierPctMap 四档当前百分比快照（键 = 档位掩码 1/2/4/8，供前端展示）
func (a *App) PaygTierPctMap() map[int]float64 {
	masks := [4]int{1, 2, 4, 8}
	out := make(map[int]float64, 4)
	for i, m := range masks {
		out[m] = a.PaygTierPct(i)
	}
	return out
}
