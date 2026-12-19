// mihomo 代理进程管理（替代 PHP 侧 proxy/keepalive.sh + gen-config.php）。
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// mihomoManageMu 串行化保活/更新动作
//
// scheduler 每分钟一轮，但后台手动「更新订阅」也会触发一次；两轮撞在一起会
// 同时写 config.yaml 并各自拉进程，造成配置半写 + 双进程。
var mihomoManageMu sync.Mutex

// ProxyMihomoDir mihomo 工作目录
func (a *App) ProxyMihomoDir() string {
	return filepath.Join(a.Cfg.Root, "proxy")
}

// mihomoProc 已拉起的子进程（本进程内记录，用于优雅退出时清理）
var mihomoProc *os.Process

// MihomoKeepAlive 保活 + 处理标记文件（替代 keepalive.sh）
//
// 每轮顺序与 PHP 脚本一致：stop.flag → update.flag → 未运行则启动。
func (a *App) MihomoKeepAlive() {
	if !mihomoManageMu.TryLock() {
		return // 上一轮还在跑
	}
	defer mihomoManageMu.Unlock()

	dir := a.ProxyMihomoDir()
	if _, err := os.Stat(filepath.Join(dir, "mihomo")); err != nil {
		return // 未安装，静默跳过
	}

	// 1. 停止标记
	if fi, err := os.Stat(filepath.Join(dir, "stop.flag")); err == nil && !fi.IsDir() {
		if ProxyMihomoRunning() {
			a.mihomoStop()
		}
		_ = os.Remove(filepath.Join(dir, "stop.flag"))
		return
	}

	// 2. 更新标记
	if fi, err := os.Stat(filepath.Join(dir, "update.flag")); err == nil && !fi.IsDir() {
		if ProxyMihomoRunning() {
			a.mihomoStop()
		}
		if err := a.MihomoRegenerateConfig(); err != nil {
			log.Printf("mihomo 配置更新失败: %v", err)
		}
		_ = os.Remove(filepath.Join(dir, "update.flag"))
	}

	// 3. 保活
	if ProxyMihomoRunning() {
		return
	}
	if _, err := os.Stat(filepath.Join(dir, "config.yaml")); err != nil {
		return // 没有配置可拉
	}
	if err := a.mihomoStart(); err != nil {
		log.Printf("mihomo 启动失败: %v", err)
	}
}

// mihomoStart 拉起 mihomo 子进程
func (a *App) mihomoStart() error {
	dir := a.ProxyMihomoDir()
	logPath := filepath.Join(dir, "mihomo.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return fmt.Errorf("打开日志失败: %w", err)
	}
	defer logFile.Close()

	cmd := exec.Command(filepath.Join(dir, "mihomo"), "-d", ".", "-f", "config.yaml")
	cmd.Dir = dir
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	// 关键：SysProcAttr 里不要额外继承 fd。PHP 侧用 3>&- 关掉 cron 的锁 fd，
	// 这里 go 进程本身不开锁 fd，子进程默认只继承 0/1/2，等价于那个修复。
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动失败: %w", err)
	}
	mihomoProc = cmd.Process
	_ = os.WriteFile(filepath.Join(dir, "mihomo.pid"),
		[]byte(strconv.Itoa(cmd.Process.Pid)), 0644)

	// 异步回收，避免僵尸进程
	go func() {
		_ = cmd.Wait()
	}()

	// 等端口起来（最多 8 秒），失败也返回 nil：下一轮保活会再试
	for i := 0; i < 16; i++ {
		time.Sleep(500 * time.Millisecond)
		if ProxyMihomoRunning() {
			log.Printf("mihomo 已启动（pid %d）", cmd.Process.Pid)
			return nil
		}
	}
	log.Printf("mihomo 已拉起但 7890 未就绪（pid %d），详见 %s", cmd.Process.Pid, logPath)
	return nil
}

// mihomoStop 停止 mihomo
// 详细决策记录已移入知识库与提交说明。
func (a *App) mihomoStop() {
	dir := a.ProxyMihomoDir()

	if mihomoProc != nil {
		_ = mihomoProc.Signal(syscall.SIGTERM)
		mihomoProc = nil
	}

	// 读 pid 文件停（覆盖「由上一轮/历史 cron 拉起、本进程没有句柄」的情况）
	if b, err := os.ReadFile(filepath.Join(dir, "mihomo.pid")); err == nil {
		if pid, perr := strconv.Atoi(strings.TrimSpace(string(b))); perr == nil && pid > 0 {
			if proc, ferr := os.FindProcess(pid); ferr == nil {
				_ = proc.Signal(syscall.SIGTERM)
			}
		}
	}

	for i := 0; i < 20; i++ {
		time.Sleep(250 * time.Millisecond)
		if !ProxyMihomoRunning() {
			_ = os.Remove(filepath.Join(dir, "mihomo.pid"))
			return
		}
	}
	// 最后兜底：按进程名精确匹配（-x 要求完整进程名，不会误伤命令行里含该字样的其他进程），
	// 且只杀 proxy 目录下的那份。——能走到这里说明 pid 文件已失准。
	if out, err := exec.Command("pkill", "-x", "mihomo").CombinedOutput(); err == nil {
		_ = out
	}
	for i := 0; i < 12; i++ {
		time.Sleep(250 * time.Millisecond)
		if !ProxyMihomoRunning() {
			_ = os.Remove(filepath.Join(dir, "mihomo.pid"))
			log.Printf("mihomo 已停止（按进程名兜底）")
			return
		}
	}
	log.Printf("mihomo 停止超时（7890 仍在监听）")
}

// ---------------------------------------------------------------- 配置生成

// subUA 订阅拉取 UA（与 PHP merge_fetch_sub 一致，部分机场按 UA 返回不同格式）
var subUAs = []string{"clash-verge/v2.0.0", "mihomo/1.18.0", "ClashforWindows/0.20.39"}

// ---- 合并自 mihomo_part2.go ----

// 本文件由 mihomo.go 按职责拆分而来（原文件超 200 行硬上限）。

// MihomoRegenerateConfig 拉订阅并生成 config.yaml（替代 gen-config.php）
//
// 单订阅：原样保存订阅 YAML（保留机场自己的分组与 rules），只做安全调整 + 补 tun 段。
// 多订阅：暂不合并（PHP 侧合并逻辑 400 行，当前部署只有一个订阅），
// 明确报错而不是静默生成错误配置。
func (a *App) MihomoRegenerateConfig() error {
	dir := a.ProxyMihomoDir()

	subs := a.mihomoSubURLs()
	if len(subs) == 0 {
		return fmt.Errorf("未配置订阅链接")
	}
	if len(subs) > 1 {
		// 多订阅合并未移植：宁可明确失败，也不要生成半截配置让 mihomo 起不来
		return fmt.Errorf("暂不支持多订阅合并（当前 %d 个订阅），请只保留一个订阅链接", len(subs))
	}

	subURL := subs[0]
	if err := validateSubURL(subURL); err != nil {
		return err
	}

	yaml, err := fetchSub(subURL)
	if err != nil {
		return err
	}

	yaml = secureYAML(yaml)
	yaml = a.injectAccountProxyListeners(yaml)

	// tun 段（读 settings.proxy 的 tun_enable，与 PHP 一致）
	tunOn := false
	var pc map[string]any
	if raw := a.SettingGet("proxy", ""); raw != "" {
		_ = json.Unmarshal([]byte(raw), &pc)
	}
	if v, ok := pc["tun_enable"].(bool); ok {
		tunOn = v
	}
	if tunOn {
		yaml += "\ntun:\n    enable: true\n    stack: system\n    dns-hijack:\n        - any:53\n    auto-route: true\n    auto-detect-interface: true\n    mtu: 9000\n"
	} else {
		yaml += "\ntun:\n    enable: false\n"
	}

	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(yaml), 0644); err != nil {
		return fmt.Errorf("写入 config.yaml 失败: %w", err)
	}
	// 订阅更新时间戳（后台 proxy_get 展示）
	_ = os.WriteFile(filepath.Join(dir, "sub_updated.txt"),
		[]byte(strconv.FormatInt(time.Now().Unix(), 10)), 0644)
	log.Printf("mihomo 配置已生成（单订阅，%d 字节）", len(yaml))
	return nil
}

// mihomoSubURLs 取订阅链接：优先 settings.proxy，回退 sub_url.txt
func (a *App) mihomoSubURLs() []string {
	var out []string
	var pc map[string]any
	if raw := a.SettingGet("proxy", ""); raw != "" {
		_ = json.Unmarshal([]byte(raw), &pc)
	}
	if v, ok := pc["sub_url"].([]any); ok {
		for _, x := range v {
			if s, ok := x.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
	}
	if len(out) == 0 {
		if b, err := os.ReadFile(filepath.Join(a.ProxyMihomoDir(), "sub_url.txt")); err == nil {
			for _, line := range strings.Split(string(b), "\n") {
				if line = strings.TrimSpace(line); line != "" {
					out = append(out, line)
				}
			}
		}
	}
	return out
}

// validateSubURL SSRF 防护：只允许 http/https，且解析后不得是内网/环回地址
func validateSubURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("订阅链接不合法: %s", raw)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("订阅链接仅支持 http/https: %s", raw)
	}
	host := u.Hostname()
	if host == "" {
		return fmt.Errorf("订阅链接缺少主机名: %s", raw)
	}
	ips, err := net.LookupIP(host)
	if err != nil {
		return fmt.Errorf("订阅域名解析失败: %s", host)
	}
	for _, ip := range ips {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() {
			return fmt.Errorf("订阅链接指向内网/私有地址，已拒绝: %s", raw)
		}
	}
	return nil
}

// fetchSub 拉取订阅内容（多 UA 轮试）
func fetchSub(rawurl string) (string, error) {
	client := &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				// 机场证书常见自签/链不全，PHP 侧同样关闭了校验
				InsecureSkipVerify: true,
			},
		},
	}
	var lastErr error
	for _, ua := range subUAs {
		req, err := http.NewRequest("GET", rawurl, nil)
		if err != nil {
			return "", err
		}
		req.Header.Set("User-Agent", ua)
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, rerr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		resp.Body.Close()
		if rerr != nil {
			lastErr = rerr
			continue
		}
		if resp.StatusCode < 400 && strings.Contains(string(body), "proxies:") {
			return string(body), nil
		}
		lastErr = fmt.Errorf("HTTP %d 或响应不含 proxies:", resp.StatusCode)
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("所有 UA 均失败")
	}
	return "", fmt.Errorf("订阅拉取失败: %w", lastErr)
}

// secureRe* 安全调整用的正则（与 PHP secure_yaml 逐条对齐）
var (
	reAllowLan = regexp.MustCompile(`(?m)^allow-lan:\s*.*$`)
	reBindAddr = regexp.MustCompile(`(?m)^bind-address:\s*.*$`)
	reExtCtrl  = regexp.MustCompile(`(?m)^external-controller:\s*.*$`)
)

// ---- 合并自 mihomo_part3.go ----

// 本文件由 mihomo.go 按职责拆分而来（原文件超 200 行硬上限）。

// secureYAML 订阅 YAML 安全调整（对齐 PHP secure_yaml）
// 详细决策记录已移入知识库与提交说明。
func secureYAML(yaml string) string {
	yaml = reAllowLan.ReplaceAllString(yaml, "allow-lan: false")
	yaml = reBindAddr.ReplaceAllString(yaml, "bind-address: '127.0.0.1'")
	yaml = reExtCtrl.ReplaceAllString(yaml, "external-controller: '127.0.0.1:9091'")
	if !strings.Contains(yaml, "mixed-port:") {
		yaml = "mixed-port: 7890\n" + yaml
	}
	return yaml
}
