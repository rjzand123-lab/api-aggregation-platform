// 本文件由 mihomo.go 按职责拆分而来（原文件超 200 行硬上限）。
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
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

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
	reURLTest  = regexp.MustCompile(`(?ms)(type:\s*(?:url-test|fallback).*?)(url:\s*)(['"]?)([^'",}\s]+)(['"]?)(.*?)(interval:\s*)(\d+)`)
)
