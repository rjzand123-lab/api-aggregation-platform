// 反代账号的设备身份覆盖（后台「更换设备」）。
//
// 背景：反代渠道上游会把「设备号」当风控维度。默认情况下设备号由
// 「本机盐 + 账号 uid」派生（见 workbuddy.go 的 relayDeviceWorkBuddy）：
// 同一账号恒定、不同账号自动隔离，无需任何配置。
//
// 但本机盐是**全局**的——想给某个被标记的账号换一组干净设备号时，
// 改本机盐会连带所有账号一起变（等于全站换设备，风险更大）。
// 所以这里提供按账号的覆盖档：relay_account_state 里为该账号存一对
// device_machine / device_session，转发时优先用它。
//
// 存储与读取：
//   - 写入走 RelayStateUpsert（列已在 RelayStateColumns 白名单里）
//   - 读取走进程内 LRU 小缓存，避免每次上游请求都查一次库；
//     TTL 很短（见 deviceOverrideTTL），换了设备号最多几秒后生效
//
// 关联：internal/app/workbuddy.go（消费方）、
//
//	internal/httpsrv/adminrelayaccount.go（relay_device_reset 路由）
package app

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
	"sync"
	"time"
)

const (
	// deviceOverrideTTL 覆盖档缓存时长：短一些，换了设备号能尽快生效
	deviceOverrideTTL = 10 * time.Second
	// deviceOverrideMaxEntries 缓存上限（账号数量级，几十个足够）
	deviceOverrideMaxEntries = 256
)

type deviceOverrideEntry struct {
	machine string
	session string
	at      int64
}

var (
	deviceOverrideMu    sync.RWMutex
	deviceOverrideCache = map[string]deviceOverrideEntry{}
)

// relayDeviceOverride 取某账号的设备号覆盖（无覆盖返回 nil）
//
// key 用 account_key 作缓存键：设备号本身是按账号隔离的，同一个 account_key
// 在不同源下不会重复（uid 全局唯一）。
func (a *App) relayDeviceOverride(accountKey string) *[2]string {
	key := strings.TrimSpace(accountKey)
	if key == "" {
		return nil
	}

	deviceOverrideMu.RLock()
	if e, ok := deviceOverrideCache[key]; ok && time.Now().Unix()-e.at < int64(deviceOverrideTTL/time.Second) {
		deviceOverrideMu.RUnlock()
		if e.machine == "" || e.session == "" {
			return nil
		}
		return &[2]string{e.machine, e.session}
	}
	deviceOverrideMu.RUnlock()

	// 查库：device_machine / device_session 两列都要有值才算有效覆盖
	var machine, session string
	row, err := a.DB.QueryRow(
		"SELECT device_machine, device_session FROM relay_account_state WHERE account_key = ? LIMIT 1",
		key)
	if err == nil && row != nil {
		machine = strings.TrimSpace(strOf(row, "device_machine"))
		session = strings.TrimSpace(strOf(row, "device_session"))
	}
	if machine == "" || session == "" {
		machine, session = "", ""
	}

	deviceOverrideMu.Lock()
	if len(deviceOverrideCache) >= deviceOverrideMaxEntries {
		// 简单清理：超限就整体丢弃，避免无界增长（条目本身很便宜）
		deviceOverrideCache = map[string]deviceOverrideEntry{}
	}
	deviceOverrideCache[key] = deviceOverrideEntry{machine: machine, session: session, at: time.Now().Unix()}
	deviceOverrideMu.Unlock()

	if machine == "" || session == "" {
		return nil
	}
	return &[2]string{machine, session}
}

// RelayDeviceOverrideClear 清掉某账号的缓存（写入新设备号后调用，让改动立刻生效）
func RelayDeviceOverrideClear(accountKey string) {
	key := strings.TrimSpace(accountKey)
	if key == "" {
		return
	}
	deviceOverrideMu.Lock()
	delete(deviceOverrideCache, key)
	deviceOverrideMu.Unlock()
}

// NewRelayDevicePair 生成一组新的设备号（36 位小写十六进制）
//
// 与默认派生得到的形状一致：上游只校验"是两个 36 位十六进制且不是半对"，
// 不校验来源，所以随机生成即可。
func NewRelayDevicePair() (machine, session string) {
	return randomHex36(), randomHex36()
}

func randomHex36() string {
	b := make([]byte, 18) // 18 字节 = 36 个十六进制字符
	if _, err := rand.Read(b); err != nil {
		// 随机源不可用时退回时间戳派生的固定长度串，保证形状合法
		seed := hex.EncodeToString([]byte(time.Now().Format(time.RFC3339Nano)))
		if len(seed) < 36 {
			seed += strings.Repeat("0", 36-len(seed))
		}
		return seed[:36]
	}
	return hex.EncodeToString(b)
}
