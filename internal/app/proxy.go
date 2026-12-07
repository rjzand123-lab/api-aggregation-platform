// 代理与 mihomo 管理。
//
// 对齐 PHP common/proxy-config.php + common/proxy-mihomo-api.php + api/admin-routes/proxy.php。
//
// 设计要点（很重要，来自线上事故）：
//   - mihomo 的启停**不直接操作进程**，而是写标记文件（stop.flag / update.flag），
//     由 cron 里的 keepalive.sh 处理。这样 Web 层永远不需要 exec 权限，
//     也不会因为 mihomo 假死把请求拖住。
//   - 本地 mihomo API（127.0.0.1:9091）超时必须收紧到 1s 连接 / 3s 总时长：
//     曾因 mihomo 假死导致后台节点管理请求被拖住几十秒、占满 FPM worker、
//     整个后台表现为「一直加载中」。
package app

import (
	"encoding/json"
	"fmt"
	"log"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

// MihomoProxyPort mihomo 本地混合代理端口（HTTP + SOCKS）
const MihomoProxyPort = 7890

// MihomoAPIPort mihomo 本地控制 API 端口（仅绑定 127.0.0.1）
const MihomoAPIPort = 9091

// ProxyConfig 代理配置
type ProxyConfig struct {
	Mode              string   `json:"mode"`
	Type              string   `json:"type,omitempty"`
	Host              string   `json:"host,omitempty"`
	Port              int      `json:"port"`
	User              string   `json:"user,omitempty"`
	Pass              string   `json:"pass,omitempty"`
	SubURL            []string `json:"sub_url,omitempty"`
	TunEnable         bool     `json:"tun_enable,omitempty"`
	SpeedTestInterval int      `json:"speed_test_interval,omitempty"`
	SpeedTestURL      string   `json:"speed_test_url,omitempty"`
}

// ProxyMihomoRunning mihomo 是否在运行（探测本地代理端口）
func ProxyMihomoRunning() bool {
	conn, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(MihomoProxyPort), time.Second)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

// ProxyGet 读代理配置
func (a *App) ProxyGet() map[string]any {
	raw := a.SettingGet("proxy", "")
	cfg := map[string]any{
		"mode": "manual", "type": "http", "host": "", "port": 0, "user": "", "pass": "",
	}
	if raw != "" {
		var m map[string]any
		if json.Unmarshal([]byte(raw), &m) == nil {
			cfg = m
		}
	}
	cfg["mihomo_running"] = ProxyMihomoRunning()

	// 订阅更新时间：读 proxy/sub_updated.txt（cron 更新成功后写入），按订阅数展开成数组
	subFile := a.Cfg.Root + "/proxy/sub_updated.txt"
	subTs := int64(0)
	if b, err := os.ReadFile(subFile); err == nil {
		if n, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); err == nil {
			subTs = n
		}
	}
	subs := toStringList(cfg["sub_url"])
	if subTs > 0 {
		arr := make([]int64, len(subs))
		for i := range arr {
			arr[i] = subTs
		}
		cfg["sub_updated"] = arr
	} else {
		cfg["sub_updated"] = []int64{}
	}
	return cfg
}

// ProxySave 保存代理配置
func (a *App) ProxySave(cfg ProxyConfig) error {
	if cfg.Mode == "mihomo" {
		subs := make([]string, 0, len(cfg.SubURL))
		for _, u := range cfg.SubURL {
			u = strings.TrimSpace(u)
			if u == "" {
				continue
			}
			if !isHTTPURL(u) {
				return fmt.Errorf("订阅链接不合法: %s", u)
			}
			subs = append(subs, u)
		}
		if len(subs) == 0 {
			return fmt.Errorf("请至少填写一个订阅链接")
		}
		if cfg.Port < 1 || cfg.Port > 65535 {
			return fmt.Errorf("代理端口不合法（1-65535）")
		}
		interval := cfg.SpeedTestInterval
		if interval < 300 {
			interval = 300
		}
		if interval > 604800 {
			interval = 604800
		}
		testURL := strings.TrimSpace(cfg.SpeedTestURL)
		if testURL == "" {
			testURL = "http://www.gstatic.com/generate_204"
		}
		doc := map[string]any{
			"mode": "mihomo", "sub_url": subs, "port": cfg.Port,
			"tun_enable":          cfg.TunEnable,
			"speed_test_interval": interval, "speed_test_url": testURL,
		}
		if err := a.saveProxyJSON(doc); err != nil {
			return err
		}
		// 同步订阅链接到文件（cron 更新订阅时读取，CLI 无数据库连接）
		if err := os.WriteFile(a.Cfg.Root+"/proxy/sub_url.txt",
			[]byte(strings.Join(subs, "\n")+"\n"), 0644); err != nil {
			// 不把 os 原始错误透给前端：它含绝对路径（如 /www/wwwroot/.../sub_url.txt），
			// 属于信息泄漏。详细原因写日志，前端只看可操作提示。
			log.Printf("proxy: 写入订阅链接文件失败: %v", err)
			return fmt.Errorf("订阅链接保存失败，请检查 proxy 目录写入权限")
		}
		return nil
	}

	// manual 模式
	if cfg.Host != "" && (cfg.Port < 1 || cfg.Port > 65535) {
		return fmt.Errorf("代理端口不合法（1-65535）")
	}
	doc := map[string]any{
		"mode": "manual", "type": OrDefault(cfg.Type, "http"),
		"host": strings.TrimSpace(cfg.Host), "port": cfg.Port,
		"user": cfg.User, "pass": cfg.Pass,
	}
	return a.saveProxyJSON(doc)
}

func (a *App) saveProxyJSON(doc map[string]any) error {
	b, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	if err := a.SettingPut("proxy", string(b)); err != nil {
		return err
	}
	// 代理配置变了：清掉按 URL 缓存的客户端与已解析地址缓存，下次转发重建（缺陷 #5）。
	resetProxyClients()
	if a.l1 != nil {
		a.l1.del("proxy:resolved")
	}
	return nil
}
