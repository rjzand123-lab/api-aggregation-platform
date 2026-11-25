// 本文件由 proxy.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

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
