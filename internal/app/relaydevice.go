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
		// 熵源失败时 panic：旧实现退回「RFC3339Nano 时间戳补零」——同一时刻
		// 多次调用会得到相同的设备号，等于把「一账号一设备」的风控身份变成
		// 可猜测/可碰撞的值。与 install_part2.go、httpsrv/session.go 同口径
		// fail-closed，绝不把可预测串当成功返回。
		panic("crypto/rand 不可用（生成设备号失败）：" + err.Error())
	}
	return hex.EncodeToString(b)
}

// sourceProtocolOf 取某源的协议标识（空串=源不存在）
//
// 用 LoadSource 而不是 SourceByID：后者只遍历**启用中**的源，编辑一个已停用
// 的渠道时取不到协议，设备身份会错误地按通用口径派生。
func (a *App) sourceProtocolOf(sourceID int) string {
	if sourceID <= 0 {
		return ""
	}
	src := a.LoadSource(sourceID)
	if src == nil {
		return ""
	}
	return strings.TrimSpace(strOf(src, "protocol"))
}

// RelayDeviceIdentity 取某账号「实际生效」的设备身份
//
// 返回 (machine, session, overridden, errMsg)：
//   - overridden=true  用了 relay_account_state 里的覆盖档（后台随机过）
//   - overridden=false 按本机盐 + 账号派生（默认行为）
//
// 为什么不直接读覆盖档：界面上必须显示「现在到底在用哪组设备号」。
// 只读覆盖档时，没随机过的账号显示空白，管理员无法判断，也不敢点随机
// （怕覆盖掉什么）。这里返回实际值，语义才完整。
//
// 派生口径与转发路径一致（relayDeviceWorkBuddy）：同一账号在这里看到的值，
// 就是上游真正收到的值——否则「后台显示 A、上游收到 B」会让排查彻底失效。
func (a *App) RelayDeviceIdentity(sourceID int, accountKey string) (machine, session string, overridden bool, errMsg string) {
	key := strings.TrimSpace(accountKey)
	if key == "" {
		return "", "", false, "缺少 account_key"
	}
	if sourceID <= 0 {
		return "", "", false, "缺少 source_id"
	}
	// 确认账号确实属于该源：否则可以拿任意 account_key 探测设备号
	row, err := a.DB.QueryRow(
		"SELECT device_machine, device_session FROM relay_account_state WHERE source_id = ? AND account_key = ? LIMIT 1",
		sourceID, key)
	if err == nil && row != nil {
		m := strings.TrimSpace(strOf(row, "device_machine"))
		s := strings.TrimSpace(strOf(row, "device_session"))
		if m != "" && s != "" {
			return m, s, true, ""
		}
	}
	// 默认派生（与转发路径完全同一口径）
	//
	// 注意 Trae 是特例：它的 x-device-id 是 16 位纯数字（见 relayDeviceTrae），
	// 而其它协议是 36 位十六进制。若这里一律用 relayDeviceDigest，后台显示的
	// 会和上游实际收到的不是同一个值——「后台显示 A、上游收到 B」会让排查
	// 彻底失效（这正是本函数注释开头强调要避免的事）。
	if proto := a.sourceProtocolOf(sourceID); proto == "trae" {
		if d := a.relayDeviceTrae(key); d != "" {
			// Trae 只用一个 deviceId 维度，session 维度对它无意义；
			// 两个字段都回同一个值，避免界面上出现一个空字段让人误以为没配置。
			return d, d, false, ""
		}
	}
	m := a.relayDeviceDigest("machine", key)
	s := a.relayDeviceDigest("session", key)
	if m == "" || s == "" {
		return "", "", false, "无法派生设备号（本机盐不可用）"
	}
	if len(m) > 36 {
		m = m[:36]
	}
	if len(s) > 36 {
		s = s[:36]
	}
	return m, s, false, ""
}
