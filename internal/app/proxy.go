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
	"log"
	"fmt"
	"net"
	"net/http"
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
	Mode             string   `json:"mode"`
	Type             string   `json:"type,omitempty"`
	Host             string   `json:"host,omitempty"`
	Port             int      `json:"port"`
	User             string   `json:"user,omitempty"`
	Pass             string   `json:"pass,omitempty"`
	SubURL           []string `json:"sub_url,omitempty"`
	TunEnable        bool     `json:"tun_enable,omitempty"`
	SpeedTestInterval int     `json:"speed_test_interval,omitempty"`
	SpeedTestURL     string   `json:"speed_test_url,omitempty"`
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
			"tun_enable": cfg.TunEnable,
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
		"mode": "manual", "type": orDefault(cfg.Type, "http"),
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
	return a.SettingPut("proxy", string(b))
}

// MihomoControl 启停/更新 mihomo（写标记文件，由 cron 处理）
func (a *App) MihomoControl(action string) (string, error) {
	dir := a.Cfg.Root + "/proxy"
	if _, err := os.Stat(dir + "/mihomo"); err != nil {
		return "", fmt.Errorf("mihomo 未安装（proxy/mihomo 不存在）")
	}
	switch action {
	case "start":
		_ = os.Remove(dir + "/stop.flag")
	case "stop":
		if err := os.WriteFile(dir+"/stop.flag", []byte("1"), 0644); err != nil {
			log.Printf("proxy: 写入停止标记失败: %v", err)
			return "", fmt.Errorf("停止指令提交失败，请检查 proxy 目录写入权限")
		}
	case "update":
		// 未配置订阅时不提交
		cfg := a.ProxyGet()
		if len(toStringList(cfg["sub_url"])) == 0 {
			return "", fmt.Errorf("未配置订阅链接")
		}
		if err := os.WriteFile(dir+"/update.flag", []byte("1"), 0644); err != nil {
			log.Printf("proxy: 写入更新标记失败: %v", err)
			return "", fmt.Errorf("更新指令提交失败，请检查 proxy 目录写入权限")
		}
	case "status":
		// 仅查询
	default:
		return "", fmt.Errorf("未知操作: %s", action)
	}
	return "已提交，cron 将在 1 分钟内处理", nil
}

// mihomoAPI 调本地 mihomo API
//
// 超时必须收紧（连接 1s / 总 3s）：mihomo 假死时否则会拖住请求数十秒。
func mihomoAPI(path, method string, body []byte) map[string]any {
	req, err := http.NewRequest(method, "http://127.0.0.1:"+strconv.Itoa(MihomoAPIPort)+path,
		strings.NewReader(string(body)))
	if err != nil {
		return nil
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := &http.Client{
		Timeout: 3 * time.Second,
		Transport: &http.Transport{
			DialContext: (&net.Dialer{Timeout: time.Second}).DialContext,
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	var m map[string]any
	buf := make([]byte, 0, 64*1024)
	tmp := make([]byte, 8192)
	for i := 0; i < 32; i++ { // 上限 ~256KB
		n, rerr := resp.Body.Read(tmp)
		if n > 0 {
			buf = append(buf, tmp[:n]...)
		}
		if rerr != nil {
			break
		}
	}
	if json.Unmarshal(buf, &m) != nil {
		return nil
	}
	return m
}

// MihomoNodes 节点与分组清单
func (a *App) MihomoNodes() (running bool, nodes, groups []map[string]any, aiNow string) {
	running = ProxyMihomoRunning()
	if !running {
		return false, []map[string]any{}, []map[string]any{}, ""
	}
	data := mihomoAPI("/proxies", http.MethodGet, nil)
	nodes = []map[string]any{}
	groups = []map[string]any{}
	if data == nil {
		return true, nodes, groups, ""
	}
	proxies, _ := data["proxies"].(map[string]any)
	for name, pRaw := range proxies {
		p, ok := pRaw.(map[string]any)
		if !ok {
			continue
		}
		typ := strOf(p, "type")
		switch typ {
		case "Vless", "Trojan", "Hysteria2", "Shadowsocks", "Vmess", "Http", "Socks5":
			// delay<=0（mihomo 对失败测试记 0）视为无有效延迟
			var delay any
			if hist, ok := p["history"].([]any); ok && len(hist) > 0 {
				if last, ok := hist[len(hist)-1].(map[string]any); ok {
					d := intOf(last, "delay")
					if d > 0 {
						delay = d
					}
				}
			}
			nodes = append(nodes, map[string]any{
				"name": name, "type": typ, "delay": delay, "alive": boolOf(p, "alive"),
			})
		case "Selector", "URLTest", "Fallback":
			all := toStringList(p["all"])
			groups = append(groups, map[string]any{
				"name": name, "now": strOf(p, "now"), "all": all,
			})
			if name == "AI服务" {
				aiNow = strOf(p, "now")
			}
		}
	}
	return true, nodes, groups, aiNow
}

// MihomoSelect 切换分组节点
func (a *App) MihomoSelect(group, node string) bool {
	if group == "" {
		group = "AI服务"
	}
	if node == "" {
		return false
	}
	body, _ := json.Marshal(map[string]string{"name": node})
	res := mihomoAPI("/proxies/"+group, http.MethodPut, body)
	// mihomo 切换成功返回 204 无 body，此时 res 为 nil 也可能成功；
	// 用「切换后再查分组」确认，比看返回值可靠
	if res == nil {
		data := mihomoAPI("/proxies/"+group, http.MethodGet, nil)
		if data == nil {
			return false
		}
		return strOf(data, "now") == node
	}
	return true
}

// ---------------------------------------------------------------- 工具

func isHTTPURL(s string) bool {
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://")
}


// orDefault 空值回退到默认
func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}
