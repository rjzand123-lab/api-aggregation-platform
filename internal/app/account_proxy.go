// 账号级固定代理出口：每个反代账号在 mihomo 上占一个专属本地端口，
// 固定走分配给它的出口节点（不同账号不同出口 IP，避免同一 IP 被风控）。
package app

import (
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// accountProxyPortBase 账号专属本地监听端口的起始端口
	accountProxyPortBase = 7900
	// accountProxyPortSpan 端口区间的宽度（7900-7999，够百来个账号）
	accountProxyPortSpan = 100
	// accountProxySettingsKey settings 里保存账号→出口分配表的键
	accountProxySettingsKey = "account_proxy_map"
)

// AccountProxyPortBase 导出给管理端展示用（账号专属端口的起始值）
const AccountProxyPortBase = accountProxyPortBase

// AccountProxyMap 读取账号→出口节点分配表（account_key → mihomo 节点名）
func (a *App) AccountProxyMap() map[string]string {
	out := map[string]string{}
	raw := a.SettingGet(accountProxySettingsKey, "")
	if raw == "" {
		return out
	}
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}

// SetAccountProxy 给某账号分配出口节点（node 为空 = 取消分配）
func (a *App) SetAccountProxy(accountKey, node string) error {
	accountKey = strings.TrimSpace(accountKey)
	if accountKey == "" {
		return fmt.Errorf("缺少账号标识")
	}
	m := a.AccountProxyMap()
	if strings.TrimSpace(node) == "" {
		delete(m, accountKey)
	} else {
		// 同一出口节点只给一个账号：先把占着这个节点的账号改掉，
		// 否则两个账号共用一个出口 IP，风控意义就没了。
		for k, v := range m {
			if k != accountKey && v == node {
				delete(m, k)
			}
		}
		m[accountKey] = node
	}
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if err := a.SettingPut(accountProxySettingsKey, string(b)); err != nil {
		return err
	}
	// 分配改了：立刻把新监听写进 mihomo 配置并热重载，新端口当场生效。
	if err := a.syncAccountProxyToMihomo(); err != nil {
		log.Printf("账号专属出口: 同步 mihomo 配置失败（下次更新订阅时重试）: %v", err)
	}
	return nil
}

// syncAccountProxyToMihomo 把账号专属监听写进当前 config.yaml 并让 mihomo 热加载。
// 不重新拉订阅：只改 listeners 段，保留现有节点与规则。
func (a *App) syncAccountProxyToMihomo() error {
	dir := a.ProxyMihomoDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		return fmt.Errorf("读取 mihomo 配置失败: %w", err)
	}
	yaml := string(raw)
	// 先剥掉上一次注入的 listeners 段，避免重复追加
	yaml = stripAccountProxyListeners(yaml)
	yaml = a.injectAccountProxyListeners(yaml)
	if err := os.WriteFile(cfgPath, []byte(yaml), 0644); err != nil {
		return fmt.Errorf("写入 mihomo 配置失败: %w", err)
	}
	// mihomo 提供热重载：PUT /configs?force=true {path}
	body, _ := json.Marshal(map[string]any{"path": cfgPath})
	mihomoAPI("/configs?force=true", http.MethodPut, body)
	return nil
}

// stripAccountProxyListeners 去掉配置里我们追加的 listeners 段（\nlisteners:\n  - name: acct-...）
func stripAccountProxyListeners(yaml string) string {
	idx := strings.Index(yaml, "\nlisteners:\n")
	if idx < 0 {
		return yaml
	}
	// 只剥自己写的那段：从 listeners: 到下一个顶层键（非缩进行）为止
	rest := yaml[idx+len("\nlisteners:\n"):]
	lines := strings.Split(rest, "\n")
	cut := len(lines)
	for i, ln := range lines {
		if ln != "" && !strings.HasPrefix(ln, " ") {
			cut = i
			break
		}
	}
	return yaml[:idx] + "\n" + strings.Join(lines[cut:], "\n")
}

// accountProxyPort 由账号标识派生稳定端口（同一账号永远同一端口）
func accountProxyPort(accountKey string) int {
	if accountKey == "" {
		return 0
	}
	h := fnv32(accountKey)
	return accountProxyPortBase + int(h%accountProxyPortSpan)
}

// fnv32 FNV-1a 32 位哈希（不引第三方依赖）
func fnv32(s string) uint32 {
	var h uint32 = 2166136261
	for i := 0; i < len(s); i++ {
		h ^= uint32(s[i])
		h *= 16777619
	}
	return h
}

// accountProxyURL 某账号的专属代理地址；未分配出口节点时返回空串。
// live 表示该端口当前是否在监听（mihomo 未加载新配置时为 false）。
func (a *App) accountProxyURL(accountKey string) (string, bool) {
	if strings.TrimSpace(accountKey) == "" {
		return "", false
	}
	if _, ok := a.AccountProxyMap()[accountKey]; !ok {
		return "", false
	}
	port := accountProxyPort(accountKey)
	if port <= 0 {
		return "", false
	}
	return fmt.Sprintf("http://127.0.0.1:%d", port), portListening(port)
}

// portListening 探测本地端口是否在监听
func portListening(port int) bool {
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 300*time.Millisecond)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

// injectAccountProxyListeners 在 mihomo 配置里追加「账号专属监听端口」。
// 每个账号一个本地 HTTP 监听，固定绑定到它分配到的出口节点；
// 这样不同账号走不同出口 IP，互不共享同一出口。
func (a *App) injectAccountProxyListeners(yaml string) string {
	amap := a.AccountProxyMap()
	if len(amap) == 0 {
		return yaml
	}
	var b strings.Builder
	b.WriteString("\nlisteners:\n")
	for accountKey, node := range amap {
		accountKey = strings.TrimSpace(accountKey)
		node = strings.TrimSpace(node)
		if accountKey == "" || node == "" {
			continue
		}
		port := accountProxyPort(accountKey)
		if port <= 0 {
			continue
		}
		b.WriteString(fmt.Sprintf("  - name: acct-%s\n", yamlQuoteScalar(accountKey)))
		b.WriteString("    type: http\n")
		b.WriteString(fmt.Sprintf("    port: %d\n", port))
		b.WriteString("    listen: 127.0.0.1\n")
		b.WriteString(fmt.Sprintf("    proxy: %s\n", yamlQuoteScalar(node)))
	}
	if b.Len() <= len("\nlisteners:\n") {
		return yaml
	}
	return yaml + b.String()
}

// yamlQuoteScalar 把任意字符串写成 YAML 单引号标量（单引号内部 '' 转义）
func yamlQuoteScalar(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// accountProxyClient 取「当前请求所用账号」的专属代理客户端；
// 没分配出口或专属端口未监听时返回 (nil,false)，调用方退回源级代理/直连。
func (a *App) accountProxyClient(src map[string]any, headerTimeout bool) (*http.Client, bool) {
	keyID := intOf(src, "_key_id")
	if keyID <= 0 {
		return nil, false
	}
	accKey := a.accountKeyByKeyID(keyID, strOf(src, "protocol"))
	if accKey == "" {
		return nil, false
	}
	proxyURL, live := a.accountProxyURL(accKey)
	if proxyURL == "" || !live {
		return nil, false
	}
	return a.proxyClientForURL(proxyURL, headerTimeout)
}

// accountKeyByKeyID 由 source_keys.id 反查账号标识（带 30s 缓存）。
// 转发热路径每请求一次，不能反复查库。
func (a *App) accountKeyByKeyID(keyID int, protocol string) string {
	if keyID <= 0 || protocol == "" {
		return ""
	}
	cacheKey := "acctkey:" + Itoa(keyID)
	if a.l1 != nil {
		if v, ok := a.l1.get(cacheKey); ok {
			if s, ok := v.(string); ok {
				return s
			}
		}
	}
	if a.DB == nil {
		return ""
	}
	row, err := a.DB.QueryRow("SELECT key_value FROM source_keys WHERE id = ? LIMIT 1", keyID)
	if err != nil || row == nil {
		return ""
	}
	plain := a.KeyDecrypt(strOf(row, "key_value"))
	if plain == "" {
		return ""
	}
	accKey := RelayAccountKey(protocol, plain)
	if a.l1 != nil && accKey != "" {
		a.l1.set(cacheKey, accKey, 30*time.Second)
	}
	return accKey
}
